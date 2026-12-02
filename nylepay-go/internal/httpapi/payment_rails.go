package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strconv"
	"strings"

	"github.com/nyle/nylepay/internal/dto"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

type paymentRailStore interface {
	RequestTransferReversal(context.Context, int64, int64, string, string) (map[string]any, error)
	ProcessPaymentRailCallback(context.Context, []string, string, bool, map[string]any) (bool, error)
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
	UserID int64 `json:"userId"`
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
	writeError(w, http.StatusServiceUnavailable, "Bank account verification is not configured")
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
	writeError(w, http.StatusServiceUnavailable, "Bank-to-M-Pesa routing is not configured")
}

func (s *Server) visaSend(w http.ResponseWriter, r *http.Request) {
	var request visaSendRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if !s.requirePaymentUser(w, r, request.UserID) {
		return
	}
	writeError(w, http.StatusServiceUnavailable, "Visa transfers are not configured")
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
	recipient, err := s.paymentRecipient(r, strings.TrimSpace(request.ToIdentifier))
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
	if id, err := strconv.ParseInt(identifier, 10, 64); err == nil && id > 0 {
		return s.backend.UserByID(r.Context(), id)
	}
	if address, err := mail.ParseAddress(identifier); err == nil && address.Address == identifier {
		return s.backend.UserByEmail(r.Context(), strings.ToLower(address.Address))
	}
	users, err := s.backend.SearchUsers(r.Context(), "", identifier)
	if err != nil {
		return models.User{}, err
	}
	if len(users) == 0 {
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
	conversationID := firstPaymentValue(payload, "ConversationID")
	originatorID := firstPaymentValue(payload, "OriginatorConversationID")
	resultCode := firstPaymentValue(payload, "ResultCode")
	if (conversationID == "" && originatorID == "") || resultCode == "" {
		http.Error(w, "Invalid B2B callback", http.StatusBadRequest)
		return
	}
	code, err := strconv.Atoi(resultCode)
	if err != nil {
		http.Error(w, "Invalid B2B callback", http.StatusBadRequest)
		return
	}
	s.processPaymentCallback(w, r, []string{conversationID, originatorID}, "MPESA_B2B", code == 0, payload)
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
		s.processPaymentCallback(w, r, []string{reference}, "BANK", true, payload)
	case "failed", "error", "cancelled", "canceled":
		s.processPaymentCallback(w, r, []string{reference}, "BANK", false, payload)
	default:
		http.Error(w, "Bank callback status is not final", http.StatusBadRequest)
	}
}

func (s *Server) processPaymentCallback(w http.ResponseWriter, r *http.Request, references []string, provider string, success bool, details map[string]any) {
	backend, ok := s.backend.(paymentRailStore)
	if !ok {
		http.Error(w, "Payment callback processing is not configured", http.StatusServiceUnavailable)
		return
	}
	processed, err := backend.ProcessPaymentRailCallback(r.Context(), references, provider, success, details)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "No matching payment transaction", http.StatusNotFound)
			return
		}
		http.Error(w, "Unable to process payment callback", http.StatusInternalServerError)
		return
	}
	if !processed {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Callback already processed"))
		return
	}
	writeText(w, http.StatusOK, "Callback processed successfully")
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
	writeError(w, http.StatusServiceUnavailable, "Exchange account linking is not configured")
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
	writeError(w, http.StatusServiceUnavailable, "Exchange balances are not configured")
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
	writeError(w, http.StatusServiceUnavailable, "Exchange withdrawals are not configured")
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
