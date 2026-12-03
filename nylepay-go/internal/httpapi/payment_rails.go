package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strconv"
	"strings"

	"github.com/nyle/nylepay/internal/cex"
	"github.com/nyle/nylepay/internal/dto"
	"github.com/nyle/nylepay/internal/flutterwave"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/mpesa"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

type paymentRailStore interface {
	RequestTransferReversal(context.Context, int64, int64, string, string) (map[string]any, error)
	ProcessPaymentRailCallback(context.Context, []string, string, bool, map[string]any) (bool, error)
}

var errPaymentCallbackNotConfigured = errors.New("payment callback processing is not configured")

type bankRailProvider interface {
	ResolveAccount(context.Context, string, string) (string, error)
	InitiateTransfer(context.Context, flutterwave.TransferRequest) (map[string]any, error)
}

type bankProviderStore interface {
	SaveVerifiedBankDetail(context.Context, int64, string, string, string, string) (store.BankDetail, error)
	CreatePendingBankToMpesa(context.Context, store.BankToMpesaIntent) (models.Transaction, error)
	RecordBankTransferInitiation(context.Context, string, map[string]any, bool) error
	ClaimBankToMpesaDispatch(context.Context, string) (models.Transaction, bool, error)
	CompleteBankToMpesaDispatch(context.Context, int64, string, map[string]any) error
}

type cexAccountService interface {
	LinkAccount(context.Context, int64, string, string, string) error
	AggregatedBalances(context.Context, int64) (map[string]decimal.Decimal, error)
}

type visaWithdrawalStore interface {
	QueueVisaWithdrawal(context.Context, store.VisaWithdrawalIntent) (models.Transaction, error)
}

type paymentRailRecipientStore interface {
	UserByIdentifier(context.Context, string) (models.User, error)
}

type bankLinkRequest struct {
	UserID        int64  `json:"userId"`
	BankName      string `json:"bankName"`
	BankCode      string `json:"bankCode"`
	AccountNumber string `json:"accountNumber"`
	AccountName   string `json:"accountName"`
}

type bankToMpesaRequest struct {
	UserID        int64           `json:"userId"`
	BankCode      string          `json:"bankCode"`
	AccountNumber string          `json:"accountNumber"`
	Amount        decimal.Decimal `json:"amount"`
	MpesaNumber   string          `json:"mpesaNumber"`
}

type visaSendRequest struct {
	UserID        int64           `json:"userId"`
	Amount        decimal.Decimal `json:"amount"`
	Currency      string          `json:"currency"`
	Method        string          `json:"method"`
	CardNumber    string          `json:"cardNumber"`
	CVV           string          `json:"cvv"`
	RecipientName string          `json:"recipientName"`
	Country       string          `json:"country"`
}

type cexConnectRequest struct {
	UserID       int64  `json:"userId"`
	Exchange     string `json:"exchange"`
	ExchangeName string `json:"exchangeName"`
	APIKey       string `json:"apiKey"`
	APISecret    string `json:"apiSecret"`
}

type cexWithdrawRequest struct {
	UserID      int64           `json:"userId"`
	Asset       string          `json:"asset"`
	Amount      decimal.Decimal `json:"amount"`
	MpesaNumber string          `json:"mpesaNumber"`
}

func (s *Server) ConfigurePaymentWebhookSecrets(mpesaSecret, bankSecret string) {
	s.mpesaWebhookSecret = strings.TrimSpace(mpesaSecret)
	s.bankWebhookSecret = strings.TrimSpace(bankSecret)
}

func (s *Server) ConfigurePaymentRailServices(bankProvider bankRailProvider, cexService cexAccountService, callbackURL string) {
	s.bankProvider = bankProvider
	s.cexService = cexService
	s.bankCallbackURL = strings.TrimSpace(callbackURL)
}

func (s *Server) linkBank(w http.ResponseWriter, r *http.Request) {
	var request bankLinkRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if !s.requirePaymentUser(w, r, request.UserID) {
		return
	}
	if strings.TrimSpace(request.BankCode) == "" ||
		strings.TrimSpace(request.AccountNumber) == "" {
		writeError(w, http.StatusBadRequest, "Bank code and account number are required")
		return
	}
	bankCode := strings.TrimSpace(request.BankCode)
	accountNumber := strings.TrimSpace(request.AccountNumber)
	backend, storeOK := s.backend.(bankProviderStore)
	if s.bankProvider == nil || !storeOK {
		writeError(w, http.StatusServiceUnavailable, "Bank account verification is not configured")
		return
	}
	accountName, err := s.bankProvider.ResolveAccount(r.Context(), accountNumber, bankCode)
	if err != nil {
		writeError(w, flutterwave.HTTPStatus(err), "Unable to verify bank account")
		return
	}
	bankName := strings.TrimSpace(request.BankName)
	if bankName == "" {
		bankName = strings.TrimSpace(request.BankCode)
	}
	detail, err := backend.SaveVerifiedBankDetail(
		r.Context(), request.UserID, bankName, bankCode, accountNumber, accountName,
	)
	if err != nil {
		writeFinancialError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Bank account verified and linked", map[string]any{
		"id":            detail.ID,
		"bankName":      detail.BankName,
		"bankCode":      detail.BankCode,
		"accountNumber": maskAccountNumber(detail.AccountNumber),
		"accountName":   detail.AccountName,
		"status":        "VERIFIED",
	}))
}

func (s *Server) routeBankToMpesa(w http.ResponseWriter, r *http.Request) {
	var request bankToMpesaRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if !s.requirePaymentUser(w, r, request.UserID) {
		return
	}
	if request.Amount.Sign() <= 0 ||
		strings.TrimSpace(request.BankCode) == "" ||
		strings.TrimSpace(request.AccountNumber) == "" ||
		strings.TrimSpace(request.MpesaNumber) == "" {
		writeError(w, http.StatusBadRequest, "Bank details, a valid M-Pesa number, and a positive amount are required")
		return
	}
	bankCode := strings.TrimSpace(request.BankCode)
	accountNumber := strings.TrimSpace(request.AccountNumber)
	phone, err := mpesa.NormalizePhoneNumber(request.MpesaNumber)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid M-Pesa number")
		return
	}
	_, providerOK := s.mpesa.(mpesaB2CProvider)
	backend, storeOK := s.backend.(bankProviderStore)
	if s.bankProvider == nil || !providerOK || !storeOK || s.bankCallbackURL == "" {
		writeError(w, http.StatusServiceUnavailable, "Bank-to-M-Pesa routing is not configured")
		return
	}
	reference, err := newBankRouteReference()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to create bank transfer reference")
		return
	}
	transaction, err := backend.CreatePendingBankToMpesa(r.Context(), store.BankToMpesaIntent{
		UserID:        request.UserID,
		Amount:        request.Amount,
		Reference:     reference,
		BankCode:      bankCode,
		AccountNumber: accountNumber,
		MpesaNumber:   phone,
	})
	if err != nil {
		writeFinancialError(w, err)
		return
	}
	response, transferErr := s.bankProvider.InitiateTransfer(r.Context(), flutterwave.TransferRequest{
		AccountNumber: accountNumber,
		BankCode:      bankCode,
		Amount:        request.Amount,
		Currency:      "KSH",
		Narration:     "NylePay Routing to M-Pesa",
		Reference:     reference,
		CallbackURL:   s.bankCallbackURL,
	})
	definitiveFailure := flutterwave.IsDefinitiveFailure(transferErr)
	recordErr := backend.RecordBankTransferInitiation(r.Context(), reference, response, definitiveFailure)
	if transferErr != nil || recordErr != nil {
		if definitiveFailure {
			writeError(w, flutterwave.HTTPStatus(transferErr), "Bank provider could not accept the transfer request")
			return
		}
		writeJSON(w, http.StatusAccepted, dto.Ok("Bank transfer request is pending confirmation. Do not retry with a new request.", map[string]any{
			"transactionId":   transaction.ID,
			"transactionCode": transaction.TransactionCode,
			"reference":       reference,
			"status":          "PENDING",
		}))
		return
	}
	providerID, providerReference := flutterwave.ReferenceFromResponse(response)
	writeJSON(w, http.StatusAccepted, dto.Ok("Bank to M-Pesa move initiated. Waiting for bank confirmation.", map[string]any{
		"transactionId":     transaction.ID,
		"transactionCode":   transaction.TransactionCode,
		"reference":         reference,
		"providerId":        providerID,
		"providerReference": providerReference,
		"status":            "PENDING",
	}))
}

func (s *Server) visaSend(w http.ResponseWriter, r *http.Request) {
	var request visaSendRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if !s.requirePaymentUser(w, r, request.UserID) {
		return
	}
	method := strings.ToUpper(strings.TrimSpace(request.Method))
	if method == "" {
		method = "VISA_DIRECT"
	}
	if method != "VISA_DIRECT" {
		writeError(w, http.StatusBadRequest, "Unsupported card transfer method")
		return
	}
	cardNumber := digitsOnly(request.CardNumber)
	cvv := digitsOnly(request.CVV)
	if len(cardNumber) != 16 {
		writeError(w, http.StatusBadRequest, "Card number must be 16 digits")
		return
	}
	if len(cvv) < 3 || len(cvv) > 4 {
		writeError(w, http.StatusBadRequest, "Card CVV must be 3 or 4 digits")
		return
	}
	if strings.TrimSpace(request.RecipientName) == "" || strings.TrimSpace(request.Country) == "" ||
		request.Amount.Sign() <= 0 {
		writeError(w, http.StatusBadRequest, "Amount, recipient name, and country are required")
		return
	}
	currency := strings.ToUpper(strings.TrimSpace(request.Currency))
	if currency == "" {
		currency = "USD"
	}
	request.CardNumber, request.CVV = "", ""
	backend, ok := s.backend.(visaWithdrawalStore)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Visa transfers are not configured")
		return
	}
	transaction, err := backend.QueueVisaWithdrawal(r.Context(), store.VisaWithdrawalIntent{
		UserID:        request.UserID,
		Amount:        request.Amount,
		Currency:      currency,
		RecipientName: request.RecipientName,
		Country:       request.Country,
		CardLast4:     cardNumber[len(cardNumber)-4:],
	})
	if err != nil {
		writeFinancialError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("VISA transfer queued. Transaction Code: "+transaction.TransactionCode, map[string]any{
		"transactionId":   transaction.ID,
		"transactionCode": transaction.TransactionCode,
		"provider":        "VISA",
		"recipientName":   request.RecipientName,
		"cardLast4":       cardNumber[len(cardNumber)-4:],
		"country":         request.Country,
		"amount":          request.Amount,
		"currency":        currency,
		"status":          transaction.Status,
		"message":         "Card transfer is queued in NylePay. Live settlement depends on provider activation.",
	}))
}

func (s *Server) paymentTransfer(w http.ResponseWriter, r *http.Request) {
	var request dto.TransferRequest
	if !decodeBody(w, r, &request) {
		return
	}
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	if request.FromUserID != user.ID {
		writeError(w, http.StatusForbidden, "Access denied.")
		return
	}
	if request.Amount.Sign() <= 0 ||
		strings.TrimSpace(request.Currency) == "" ||
		strings.TrimSpace(request.ToIdentifier) == "" {
		writeError(w, http.StatusBadRequest, "Recipient, currency, and a positive amount are required")
		return
	}
	identifier, err := recipientIdentifierForTransfer(request.ToIdentifier, request.Currency, request.Amount)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	recipient, err := s.paymentRecipient(r, identifier)
	if err != nil {
		writeFinancialError(w, err)
		return
	}
	currency := strings.ToUpper(strings.TrimSpace(request.Currency))
	senderBalance, receiverBalance, err := s.backend.Transfer(
		r.Context(), request.FromUserID, recipient.ID, currency, request.Amount,
	)
	if err != nil {
		writeFinancialError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Transfer initiated successfully", map[string]any{
		"fromUserId":      request.FromUserID,
		"toIdentifier":    request.ToIdentifier,
		"amount":          request.Amount,
		"currency":        currency,
		"status":          "COMPLETED",
		"senderBalance":   senderBalance,
		"receiverBalance": receiverBalance,
	}))
}

func (s *Server) paymentRecipient(r *http.Request, identifier string) (models.User, error) {
	if lookup, ok := s.backend.(paymentRailRecipientStore); ok {
		user, err := lookup.UserByIdentifier(r.Context(), identifier)
		if err == nil {
			return user, nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return models.User{}, err
		}
		return models.User{}, store.ErrNotFound
	}
	if address, err := mail.ParseAddress(identifier); err == nil && address.Address == identifier {
		user, err := s.backend.UserByEmail(r.Context(), strings.ToLower(address.Address))
		if err != nil || !user.EmailVerified {
			return models.User{}, store.ErrNotFound
		}
		return user, nil
	}
	users, err := s.backend.SearchUsers(r.Context(), "", identifier)
	if err != nil {
		return models.User{}, err
	}
	if len(users) == 0 || !users[0].MpesaVerified {
		return models.User{}, store.ErrNotFound
	}
	return users[0], nil
}

func (s *Server) requestPaymentReversal(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "Invalid transaction ID")
		return
	}
	var request dto.ReversalRequest
	if !decodeBody(w, r, &request) {
		return
	}
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	if request.SenderUserID != 0 && request.SenderUserID != user.ID {
		writeError(w, http.StatusForbidden, "Access denied.")
		return
	}
	if strings.TrimSpace(request.Reason) == "" {
		writeError(w, http.StatusBadRequest, "A reversal reason is required")
		return
	}
	backend, ok := s.backend.(paymentRailStore)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Transfer reversal requests are not available")
		return
	}
	result, err := backend.RequestTransferReversal(
		r.Context(), user.ID, id, strings.TrimSpace(request.Reason), strings.TrimSpace(request.ContactPhone),
	)
	if err != nil {
		writeFinancialError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Reversal request submitted", result))
}

func (s *Server) paymentConvert(w http.ResponseWriter, r *http.Request) {
	var request dto.ConversionRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if !s.requirePaymentUser(w, r, request.UserID) {
		return
	}
	from := strings.ToUpper(strings.TrimSpace(request.FromCurrency))
	to := strings.ToUpper(strings.TrimSpace(request.ToCurrency))
	if request.Amount.Sign() <= 0 || from == "" || to == "" {
		writeError(w, http.StatusBadRequest, "Valid currencies and a positive amount are required")
		return
	}
	rate := conversionRate(from, to)
	converted, effectiveRate, err := s.backend.Convert(r.Context(), request.UserID, from, to, request.Amount, rate)
	if err != nil {
		writeFinancialError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Currency conversion completed", map[string]any{
		"fromCurrency": from,
		"toCurrency":   to,
		"amount":       request.Amount,
		"exchangeRate": effectiveRate,
		"finalAmount":  converted,
		"status":       "COMPLETED",
	}))
}

func (s *Server) mpesaB2BWebhook(w http.ResponseWriter, r *http.Request) {
	if !s.verifyMpesaB2BCallback(w, r) {
		return
	}
	var payload map[string]any
	if !decodeBody(w, r, &payload) {
		return
	}
	details := mpesaDisbursementDetails(payload)
	conversationID := mpesaString(details["ConversationID"])
	originatorID := mpesaString(details["OriginatorConversationID"])
	resultCode := mpesaString(details["ResultCode"])
	if (conversationID == "" && originatorID == "") || resultCode == "" {
		http.Error(w, "Invalid B2B callback", http.StatusBadRequest)
		return
	}
	code, err := strconv.Atoi(resultCode)
	if err != nil {
		http.Error(w, "Invalid B2B callback", http.StatusBadRequest)
		return
	}
	references := []string{conversationID, originatorID, mpesaString(details["TransactionID"])}
	if backend, ok := s.backend.(localMpesaCallbackStore); ok {
		processed, localErr := backend.ProcessLocalMpesaPaymentCallback(
			r.Context(), references, false, resultCode, details,
		)
		if localErr == nil {
			writePaymentCallbackResult(w, processed)
			return
		}
		if !errors.Is(localErr, store.ErrNotFound) {
			writePaymentCallbackError(w, localErr)
			return
		}
	}
	processed, err := s.processPaymentCallback(r, references, "MPESA_B2B", code == 0, details)
	if err != nil {
		writePaymentCallbackError(w, err)
		return
	}
	writePaymentCallbackResult(w, processed)
}

func (s *Server) verifyMpesaB2BCallback(w http.ResponseWriter, r *http.Request) bool {
	if s.mpesaWebhookSecret == "" {
		http.Error(w, "Payment callback verification is not configured", http.StatusServiceUnavailable)
		return false
	}
	provided := strings.TrimSpace(r.Header.Get("X-Mpesa-Webhook-Secret"))
	if provided == "" {
		provided = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	if subtle.ConstantTimeCompare([]byte(provided), []byte(s.mpesaWebhookSecret)) != 1 {
		http.Error(w, "Unauthorized: invalid or missing callback signature", http.StatusUnauthorized)
		return false
	}
	return true
}

func (s *Server) bankWebhook(w http.ResponseWriter, r *http.Request) {
	if !s.verifyCallbackSecret(w, r, "X-Verif-Hash", s.bankWebhookSecret) {
		return
	}
	var payload map[string]any
	if !decodeBody(w, r, &payload) {
		return
	}
	reference := firstPaymentValue(payload, "tx_ref", "reference", "transaction_reference")
	status := strings.ToLower(firstPaymentValue(payload, "status"))
	if reference == "" {
		http.Error(w, "Invalid bank callback", http.StatusBadRequest)
		return
	}
	switch status {
	case "successful", "success", "completed":
		processed, err := s.processPaymentCallback(r, []string{reference}, "BANK", true, payload)
		if err != nil {
			writePaymentCallbackError(w, err)
			return
		}
		if err := s.dispatchBankToMpesa(r, reference); err != nil {
			http.Error(w, "Unable to process bank-to-M-Pesa route", http.StatusInternalServerError)
			return
		}
		writePaymentCallbackResult(w, processed)
	case "failed", "error", "cancelled", "canceled":
		processed, err := s.processPaymentCallback(r, []string{reference}, "BANK", false, payload)
		if err != nil {
			writePaymentCallbackError(w, err)
			return
		}
		writePaymentCallbackResult(w, processed)
	default:
		http.Error(w, "Bank callback status is not final", http.StatusBadRequest)
	}
}

func (s *Server) processPaymentCallback(r *http.Request, references []string, provider string, success bool, details map[string]any) (bool, error) {
	backend, ok := s.backend.(paymentRailStore)
	if !ok {
		return false, errPaymentCallbackNotConfigured
	}
	return backend.ProcessPaymentRailCallback(r.Context(), references, provider, success, details)
}

func (s *Server) dispatchBankToMpesa(r *http.Request, reference string) error {
	provider, providerOK := s.mpesa.(mpesaB2CProvider)
	backend, storeOK := s.backend.(bankProviderStore)
	if !providerOK || !storeOK {
		return nil
	}
	transaction, claimed, err := backend.ClaimBankToMpesaDispatch(r.Context(), reference)
	if err != nil || !claimed {
		return err
	}
	metadata := make(map[string]any)
	if err := json.Unmarshal([]byte(transaction.Metadata), &metadata); err != nil {
		return backend.CompleteBankToMpesaDispatch(r.Context(), transaction.ID, "UNKNOWN", map[string]any{
			"reason": "routing metadata could not be decoded",
		})
	}
	phone := strings.TrimSpace(fmt.Sprint(metadata["mpesaNumber"]))
	if phone == "" || phone == "<nil>" {
		return backend.CompleteBankToMpesaDispatch(r.Context(), transaction.ID, "UNKNOWN", map[string]any{
			"reason": "M-Pesa destination is missing",
		})
	}
	response, dispatchErr := provider.InitiateB2C(r.Context(), phone, transaction.Amount, "NylePay Bank->M-Pesa")
	if dispatchErr != nil {
		status := "UNKNOWN"
		if mpesa.IsDefinitiveB2CFailure(dispatchErr) {
			status = "REJECTED"
		}
		return backend.CompleteBankToMpesaDispatch(r.Context(), transaction.ID, status, map[string]any{
			"reason": "M-Pesa provider did not confirm dispatch",
		})
	}
	if responseCode := mpesaString(response["ResponseCode"]); responseCode != "" && responseCode != "0" {
		return backend.CompleteBankToMpesaDispatch(r.Context(), transaction.ID, "REJECTED", map[string]any{
			"reason": "M-Pesa provider rejected dispatch",
		})
	}
	return backend.CompleteBankToMpesaDispatch(r.Context(), transaction.ID, "SUBMITTED", response)
}

func (s *Server) connectCEX(w http.ResponseWriter, r *http.Request) {
	var request cexConnectRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if !s.requirePaymentUser(w, r, request.UserID) {
		return
	}
	if strings.TrimSpace(request.Exchange) == "" {
		request.Exchange = request.ExchangeName
	}
	if strings.TrimSpace(request.Exchange) == "" || request.APIKey == "" || request.APISecret == "" {
		writeError(w, http.StatusBadRequest, "Exchange, API key, and API secret are required")
		return
	}
	if s.cexService == nil {
		writeError(w, http.StatusServiceUnavailable, "Exchange account linking is not configured")
		return
	}
	err := s.cexService.LinkAccount(
		r.Context(), request.UserID, request.Exchange, request.APIKey, request.APISecret,
	)
	request.APIKey, request.APISecret = "", ""
	if err != nil {
		switch {
		case errors.Is(err, cex.ErrUnavailable):
			writeError(w, http.StatusServiceUnavailable, err.Error())
		case errors.Is(err, cex.ErrUnsupported):
			writeError(w, http.StatusBadRequest, "Unsupported exchange")
		case errors.Is(err, cex.ErrInvalidCredential):
			writeError(w, http.StatusBadRequest, "Exchange API credentials could not be verified")
		default:
			writeError(w, http.StatusBadGateway, "Unable to link exchange account")
		}
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok[any]("Successfully linked "+strings.ToUpper(request.Exchange)+" account", nil))
}

func (s *Server) linkCEX(w http.ResponseWriter, r *http.Request) {
	var request cexConnectRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.Exchange) == "" {
		request.Exchange = request.ExchangeName
	}
	if !s.requirePaymentUser(w, r, request.UserID) {
		return
	}
	exchangeName := strings.TrimSpace(request.Exchange)
	exchange := strings.ToUpper(exchangeName)
	if exchange == "" || strings.TrimSpace(request.APIKey) == "" || strings.TrimSpace(request.APISecret) == "" {
		writeError(w, http.StatusBadRequest, "Exchange, API key, and API secret are required")
		return
	}
	if s.cexService == nil {
		writeError(w, http.StatusServiceUnavailable, "Exchange account linking is not configured")
		return
	}
	err := s.cexService.LinkAccount(r.Context(), request.UserID, exchange, request.APIKey, request.APISecret)
	request.APIKey, request.APISecret = "", ""
	if err != nil {
		switch {
		case errors.Is(err, cex.ErrUnavailable):
			writeError(w, http.StatusServiceUnavailable, err.Error())
		case errors.Is(err, cex.ErrUnsupported):
			writeError(w, http.StatusBadRequest, "Unsupported exchange")
		case errors.Is(err, cex.ErrInvalidCredential):
			writeError(w, http.StatusBadRequest, "Exchange API credentials could not be verified")
		default:
			writeError(w, http.StatusBadGateway, "Unable to link exchange account")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": exchangeName + " linked successfully"})
}

func (s *Server) cexBalances(w http.ResponseWriter, r *http.Request) {
	userID, err := strconv.ParseInt(r.PathValue("userId"), 10, 64)
	if err != nil || userID <= 0 {
		writeError(w, http.StatusBadRequest, "Invalid user ID")
		return
	}
	if !s.requirePaymentUser(w, r, userID) {
		return
	}
	if s.cexService == nil {
		writeError(w, http.StatusServiceUnavailable, "Exchange balances are not configured")
		return
	}
	balances, err := s.cexService.AggregatedBalances(r.Context(), userID)
	if err != nil {
		if errors.Is(err, cex.ErrUnavailable) {
			writeError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		writeError(w, http.StatusBadGateway, "Unable to retrieve exchange balances")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Balances fetched successfully", balances))
}

func (s *Server) cexBalancesByQuery(w http.ResponseWriter, r *http.Request) {
	userID, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("userId")), 10, 64)
	if err != nil || userID <= 0 {
		writeError(w, http.StatusBadRequest, "Invalid user ID")
		return
	}
	if !s.requirePaymentUser(w, r, userID) {
		return
	}
	if s.cexService == nil {
		writeError(w, http.StatusServiceUnavailable, "Exchange balances are not configured")
		return
	}
	balances, err := s.cexService.AggregatedBalances(r.Context(), userID)
	if err != nil {
		if errors.Is(err, cex.ErrUnavailable) {
			writeError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		writeError(w, http.StatusBadGateway, "Unable to retrieve exchange balances")
		return
	}
	writeJSON(w, http.StatusOK, balances)
}

func (s *Server) cexWithdraw(w http.ResponseWriter, r *http.Request) {
	var request cexWithdrawRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if !s.requirePaymentUser(w, r, request.UserID) {
		return
	}
	if strings.TrimSpace(request.Asset) == "" || request.Amount.Sign() <= 0 ||
		strings.TrimSpace(request.MpesaNumber) == "" {
		writeError(w, http.StatusBadRequest, "Asset, M-Pesa number, and a positive amount are required")
		return
	}
	writeError(w, http.StatusServiceUnavailable, "CEX-to-M-Pesa withdrawals remain disabled; Java does not complete the M-Pesa payout")
}

func (s *Server) cexWithdrawByQuery(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	userID, userErr := strconv.ParseInt(strings.TrimSpace(query.Get("userId")), 10, 64)
	amount, amountErr := decimal.NewFromString(strings.TrimSpace(query.Get("amount")))
	if userErr != nil || userID <= 0 || amountErr != nil || amount.Sign() <= 0 ||
		strings.TrimSpace(query.Get("asset")) == "" || strings.TrimSpace(query.Get("mpesaNumber")) == "" {
		writeError(w, http.StatusBadRequest, "User ID, asset, M-Pesa number, and a positive amount are required")
		return
	}
	if !s.requirePaymentUser(w, r, userID) {
		return
	}
	writeError(w, http.StatusServiceUnavailable,
		"CEX-to-M-Pesa withdrawals remain disabled; Java does not complete the M-Pesa payout")
}

func (s *Server) requirePaymentUser(w http.ResponseWriter, r *http.Request, requestedID int64) bool {
	if requestedID <= 0 {
		writeError(w, http.StatusBadRequest, "A valid user ID is required")
		return false
	}
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return false
	}
	if user.ID != requestedID {
		writeError(w, http.StatusForbidden, "Access denied.")
		return false
	}
	return true
}

func (s *Server) verifyCallbackSecret(w http.ResponseWriter, r *http.Request, header, configured string) bool {
	if configured == "" {
		http.Error(w, "Payment callback verification is not configured", http.StatusServiceUnavailable)
		return false
	}
	provided := strings.TrimSpace(r.Header.Get(header))
	if subtle.ConstantTimeCompare([]byte(provided), []byte(configured)) != 1 {
		http.Error(w, "Unauthorized: invalid or missing callback signature", http.StatusUnauthorized)
		return false
	}
	return true
}

func firstPaymentValue(payload map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := payload[key]; ok {
			if text := strings.TrimSpace(fmt.Sprint(value)); text != "" && text != "<nil>" {
				return text
			}
		}
	}
	if data, ok := payload["data"].(map[string]any); ok {
		for _, key := range keys {
			if value, ok := data[key]; ok {
				if text := strings.TrimSpace(fmt.Sprint(value)); text != "" && text != "<nil>" {
					return text
				}
			}
		}
	}
	return ""
}

func writePaymentCallbackError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "No matching payment transaction", http.StatusNotFound)
		return
	}
	if errors.Is(err, errPaymentCallbackNotConfigured) {
		http.Error(w, "Payment callback processing is not configured", http.StatusServiceUnavailable)
		return
	}
	http.Error(w, "Unable to process payment callback", http.StatusInternalServerError)
}

func writePaymentCallbackResult(w http.ResponseWriter, processed bool) {
	if !processed {
		writeText(w, http.StatusOK, "Callback already processed")
		return
	}
	writeText(w, http.StatusOK, "Callback processed successfully")
}

func newBankRouteReference() (string, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return "BANK2MPESA_" + hex.EncodeToString(random), nil
}

func maskAccountNumber(account string) string {
	account = strings.TrimSpace(account)
	if len(account) <= 4 {
		return strings.Repeat("*", len(account))
	}
	return strings.Repeat("*", len(account)-4) + account[len(account)-4:]
}

func digitsOnly(value string) string {
	var digits strings.Builder
	digits.Grow(len(value))
	for _, character := range value {
		if character >= '0' && character <= '9' {
			digits.WriteRune(character)
		}
	}
	return digits.String()
}
