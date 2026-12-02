package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/nyle/nylepay/internal/dto"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/mpesa"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

type localMpesaPaymentStore interface {
	ReserveLocalMpesaPayment(context.Context, store.LocalMpesaPaymentIntent) (store.LocalMpesaPaymentReservation, error)
	UpdateLocalMpesaPaymentProviderResponse(context.Context, int64, map[string]any) (models.Transaction, error)
	FailLocalMpesaPaymentInitiation(context.Context, int64, map[string]any) error
}

type localMpesaCallbackStore interface {
	ProcessLocalMpesaPaymentCallback(context.Context, []string, bool, string, map[string]any) (bool, error)
}

func (s *Server) localMpesaTill(w http.ResponseWriter, r *http.Request) {
	s.initiateLocalMpesaPayment(w, r, "TILL")
}

func (s *Server) localMpesaPaybill(w http.ResponseWriter, r *http.Request) {
	s.initiateLocalMpesaPayment(w, r, "PAYBILL")
}

func (s *Server) localMpesaPochi(w http.ResponseWriter, r *http.Request) {
	s.initiateLocalMpesaPayment(w, r, "POCHI")
}

func (s *Server) localMpesaSend(w http.ResponseWriter, r *http.Request) {
	s.initiateLocalMpesaPayment(w, r, "SEND_MONEY")
}

func (s *Server) initiateLocalMpesaPayment(w http.ResponseWriter, r *http.Request, paymentType string) {
	var request dto.LocalPaymentRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if !s.requirePaymentUser(w, r, request.UserID) {
		return
	}
	if strings.TrimSpace(request.PaymentType) == "" {
		writeError(w, http.StatusBadRequest, "paymentType is required (TILL, PAYBILL, POCHI, SEND)")
		return
	}
	if request.Amount.LessThan(decimal.NewFromInt(1)) {
		writeError(w, http.StatusBadRequest, "Amount must be at least KES 1")
		return
	}
	if request.Amount.GreaterThan(decimal.NewFromInt(999999)) {
		writeError(w, http.StatusBadRequest, "Maximum single payment amount is KES 999,999")
		return
	}

	destination := ""
	accountNumber := strings.TrimSpace(request.AccountNumber)
	var phone string
	switch paymentType {
	case "TILL":
		destination = strings.TrimSpace(request.TillNumber)
		if destination == "" {
			writeError(w, http.StatusBadRequest, "tillNumber is required for Till payments")
			return
		}
	case "PAYBILL":
		destination = strings.TrimSpace(request.PaybillNumber)
		if destination == "" {
			writeError(w, http.StatusBadRequest, "paybillNumber is required for Paybill payments")
			return
		}
	case "POCHI", "SEND_MONEY":
		if strings.TrimSpace(request.RecipientPhone) == "" {
			if paymentType == "POCHI" {
				writeError(w, http.StatusBadRequest, "recipientPhone is required for Pochi payments")
			} else {
				writeError(w, http.StatusBadRequest, "recipientPhone is required for Send Money")
			}
			return
		}
		var err error
		phone, err = mpesa.NormalizePhoneNumber(request.RecipientPhone)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if paymentType == "POCHI" {
			destination, accountNumber = "440000", phone
		} else {
			destination, accountNumber = phone, ""
		}
	}
	if paymentType != "SEND_MONEY" && !request.Amount.Equal(request.Amount.Truncate(0)) {
		writeError(w, http.StatusBadRequest, "M-Pesa B2B amount must be a whole number of shillings")
		return
	}

	var initiate func(context.Context, string, decimal.Decimal, string) (map[string]any, error)
	if paymentType == "SEND_MONEY" {
		provider, ok := s.mpesa.(mpesaB2CProvider)
		if !ok {
			writeError(w, http.StatusServiceUnavailable, "M-Pesa Send Money is not configured")
			return
		}
		initiate = func(ctx context.Context, _ string, amount decimal.Decimal, remarks string) (map[string]any, error) {
			return provider.InitiateB2C(ctx, phone, amount, remarks)
		}
	} else {
		provider, ok := s.mpesa.(localMpesaB2BProvider)
		if !ok {
			writeError(w, http.StatusServiceUnavailable, "M-Pesa local payments are not configured")
			return
		}
		commandID := "BusinessPayBill"
		recipient := destination
		switch paymentType {
		case "TILL":
			commandID = "BusinessBuyGoods"
		case "POCHI":
			recipient = "440000"
		}
		initiate = func(ctx context.Context, transactionCode string, amount decimal.Decimal, remarks string) (map[string]any, error) {
			accountReference := accountNumber
			switch paymentType {
			case "TILL":
				accountReference = "NPY_TILL_" + strings.ReplaceAll(transactionCode, "-", "")
			case "PAYBILL":
				if accountReference == "" {
					accountReference = "NPY_PBL_" + strings.ReplaceAll(transactionCode, "-", "")
				}
			case "POCHI":
				accountReference = phone
			}
			return provider.InitiateB2B(ctx, commandID, recipient, accountReference, amount, remarks)
		}
	}

	backend, ok := s.backend.(localMpesaPaymentStore)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Local M-Pesa payment processing is not configured")
		return
	}
	reservation, err := backend.ReserveLocalMpesaPayment(r.Context(), store.LocalMpesaPaymentIntent{
		UserID:        request.UserID,
		PaymentType:   paymentType,
		Amount:        request.Amount,
		Destination:   destination,
		AccountNumber: accountNumber,
		Description:   request.Description,
	})
	if err != nil {
		writeFinancialError(w, err)
		return
	}

	remarks := strings.TrimSpace(request.Description)
	if remarks == "" {
		remarks = localMpesaDefaultRemarks(paymentType)
	}
	response, err := initiate(r.Context(), reservation.Transaction.TransactionCode, request.Amount, remarks)
	if err != nil {
		definitive := mpesa.IsDefinitiveB2CFailure(err)
		if paymentType != "SEND_MONEY" {
			definitive = mpesa.IsDefinitiveB2BFailure(err)
		}
		if definitive {
			if failErr := backend.FailLocalMpesaPaymentInitiation(r.Context(), reservation.Transaction.ID, map[string]any{
				"reason": "M-Pesa rejected the local payment initiation",
			}); failErr == nil {
				writeError(w, http.StatusBadRequest, "Unable to initiate M-Pesa payment")
				return
			}
		}
		writeLocalMpesaPaymentResponse(w, http.StatusAccepted, "Payment request is processing. Provider confirmation is pending.",
			reservation.Transaction, paymentType, destination, phone, accountNumber, request.Amount, nil)
		return
	}
	if response == nil {
		response = make(map[string]any)
	}
	switch paymentType {
	case "TILL":
		response["transactionType"] = "B2B_TILL"
		response["tillNumber"] = destination
	case "PAYBILL":
		response["transactionType"] = "B2B_PAYBILL"
		response["paybillNumber"] = destination
		response["accountReference"] = nullableResponseValue(accountNumber)
	case "POCHI":
		response["transactionType"] = "B2B_PAYBILL"
		response["paybillNumber"] = "440000"
		response["accountReference"] = phone
	}
	if code := mpesaString(response["ResponseCode"]); code != "" && code != "0" {
		if failErr := backend.FailLocalMpesaPaymentInitiation(r.Context(), reservation.Transaction.ID, map[string]any{
			"reason":           "M-Pesa rejected the local payment initiation",
			"providerResponse": response,
		}); failErr == nil {
			writeError(w, http.StatusBadRequest, "Unable to initiate M-Pesa payment")
			return
		}
		writeLocalMpesaPaymentResponse(w, http.StatusAccepted, "Payment request is processing. Provider confirmation is pending.",
			reservation.Transaction, paymentType, destination, phone, accountNumber, request.Amount, response)
		return
	}
	transaction, err := backend.UpdateLocalMpesaPaymentProviderResponse(r.Context(), reservation.Transaction.ID, response)
	if err != nil {
		writeLocalMpesaPaymentResponse(w, http.StatusAccepted, "Payment request is processing. Provider confirmation is pending.",
			reservation.Transaction, paymentType, destination, phone, accountNumber, request.Amount, response)
		return
	}
	if firstNonBlank(
		mpesaString(response["ConversationID"]),
		mpesaString(response["OriginatorConversationID"]),
		mpesaString(response["TransactionID"]),
	) == "" {
		writeLocalMpesaPaymentResponse(w, http.StatusAccepted, "Payment request is processing. Provider confirmation is pending.",
			transaction, paymentType, destination, phone, accountNumber, request.Amount, response)
		return
	}
	message := "Local payment initiated. Transaction Code: " + transaction.TransactionCode
	if paymentType == "SEND_MONEY" {
		message = "Send Money initiated. Transaction Code: " + transaction.TransactionCode
	}
	writeLocalMpesaPaymentResponse(w, http.StatusOK, message, transaction, paymentType,
		destination, phone, accountNumber, request.Amount, response)
}

func writeLocalMpesaPaymentResponse(
	w http.ResponseWriter,
	status int,
	message string,
	transaction models.Transaction,
	paymentType, destination, phone, accountNumber string,
	amount decimal.Decimal,
	mpesaResponse map[string]any,
) {
	data := map[string]any{
		"transactionId":   transaction.ID,
		"transactionCode": transaction.TransactionCode,
		"amount":          amount,
		"status":          transaction.Status,
		"mpesaResponse":   mpesaResponse,
	}
	switch paymentType {
	case "TILL":
		data["tillNumber"] = destination
	case "PAYBILL":
		data["paybillNumber"] = destination
		data["accountNumber"] = accountNumber
	case "POCHI", "SEND_MONEY":
		data["recipientPhone"] = phone
	}
	writeJSON(w, status, dto.Ok(message, data))
}

func localMpesaDefaultRemarks(paymentType string) string {
	switch paymentType {
	case "TILL":
		return "NylePay Till Payment"
	case "PAYBILL":
		return "NylePay Paybill Payment"
	case "POCHI":
		return "NylePay Pochi Payment"
	default:
		return "NylePay Send Money"
	}
}

func nullableResponseValue(value string) any {
	if value == "" {
		return nil
	}
	return value
}
