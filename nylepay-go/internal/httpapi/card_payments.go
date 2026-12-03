package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/card"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

type cardPaymentStore interface {
	CreatePendingCardDeposit(context.Context, store.CardPaymentIntent) (models.Transaction, error)
	ProcessPaystackPaymentSuccess(context.Context, string, decimal.Decimal, string) (bool, error)
	ProcessStripePaymentSuccess(context.Context, string, int64, string) (bool, error)
}

type cardDepositRequest struct {
	Amount      decimal.Decimal `json:"amount"`
	Currency    string          `json:"currency"`
	Email       string          `json:"email"`
	CallbackURL string          `json:"callbackUrl"`
}

func (s *Server) ConfigureCardPaymentServices(paystack *card.PaystackClient, stripe *card.StripeClient) {
	s.paystackCard = paystack
	s.stripeCard = stripe
}

func (s *Server) initiatePaystackCard(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	var request cardDepositRequest
	if !decodeBody(w, r, &request) {
		return
	}
	currency := strings.TrimSpace(request.Currency)
	if currency == "" {
		currency = "KES"
	}
	if request.Amount.Sign() <= 0 || !hasWholeMinorUnit(request.Amount) {
		writeError(w, http.StatusBadRequest, "Amount must be positive and no more precise than two decimal places")
		return
	}
	if cardDepositBlockedByAML(user.ID, request.Amount, currency) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Transaction blocked by AML screening"})
		return
	}
	if s.paystackCard == nil {
		writeError(w, http.StatusServiceUnavailable, "Paystack card payments are not configured")
		return
	}
	reference, err := newPaystackCardReference()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to create card payment reference")
		return
	}
	email := strings.TrimSpace(request.Email)
	if email == "" {
		email = user.Email
	}
	providerResult, err := s.paystackCard.InitializeTransaction(r.Context(), card.PaystackInitializeRequest{
		Email:       email,
		Amount:      request.Amount,
		Currency:    currency,
		Reference:   reference,
		CallbackURL: request.CallbackURL,
	})
	if err != nil {
		writeCardProviderError(w, err, "Unable to initialize Paystack payment")
		return
	}
	backend, ok := s.backend.(cardPaymentStore)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Card payment processing is not configured")
		return
	}
	transaction, err := backend.CreatePendingCardDeposit(r.Context(), store.CardPaymentIntent{
		UserID: user.ID, Provider: "PAYSTACK", Amount: request.Amount,
		Currency: currency, ExternalID: reference,
	})
	if err != nil {
		writeCardStoreError(w, err)
		return
	}
	paystackData := providerResult["data"]
	if paystackData == nil {
		paystackData = map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"transactionId": transaction.ID,
		"reference":     reference,
		"provider":      "PAYSTACK",
		"paystackData":  paystackData,
	})
}

func (s *Server) initiateStripeCard(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	var request cardDepositRequest
	if !decodeBody(w, r, &request) {
		return
	}
	currency := strings.TrimSpace(request.Currency)
	if currency == "" {
		currency = "usd"
	}
	if request.Amount.Sign() <= 0 || !hasWholeMinorUnit(request.Amount) {
		writeError(w, http.StatusBadRequest, "Amount must be positive and no more precise than two decimal places")
		return
	}
	if cardDepositBlockedByAML(user.ID, request.Amount, currency) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Transaction blocked by AML screening"})
		return
	}
	if s.stripeCard == nil {
		writeError(w, http.StatusServiceUnavailable, "Stripe card payments are not configured")
		return
	}
	amountCents, ok := toMinorUnitInt64(request.Amount)
	if !ok {
		writeError(w, http.StatusBadRequest, "Amount is outside the supported range")
		return
	}
	idempotencyKey := fmt.Sprintf("NPY-STR-%d-%d", user.ID, timeNowUnixMilli())
	providerResult, err := s.stripeCard.CreatePaymentIntent(
		r.Context(), amountCents, currency, "NylePay Wallet Top-up", idempotencyKey,
	)
	if err != nil {
		writeCardProviderError(w, err, "Unable to initialize Stripe payment")
		return
	}
	paymentIntentID := cardString(providerResult["id"])
	clientSecret := cardString(providerResult["client_secret"])
	if paymentIntentID == "" || clientSecret == "" {
		writeError(w, http.StatusBadGateway, "Stripe returned an incomplete payment intent")
		return
	}
	backend, ok := s.backend.(cardPaymentStore)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Card payment processing is not configured")
		return
	}
	transaction, err := backend.CreatePendingCardDeposit(r.Context(), store.CardPaymentIntent{
		UserID: user.ID, Provider: "STRIPE", Amount: request.Amount,
		Currency: strings.ToUpper(currency), ExternalID: paymentIntentID,
	})
	if err != nil {
		writeCardStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"transactionId":   transaction.ID,
		"clientSecret":    clientSecret,
		"paymentIntentId": paymentIntentID,
		"provider":        "STRIPE",
	})
}

func (s *Server) paystackCardWebhook(w http.ResponseWriter, r *http.Request) {
	if s.paystackCard == nil {
		writeText(w, http.StatusServiceUnavailable, "Paystack webhook verification is not configured")
		return
	}
	rawBody, err := readCardWebhookBody(w, r)
	if err != nil {
		writeText(w, http.StatusBadRequest, "Parse error")
		return
	}
	if !s.paystackCard.VerifyWebhookSignature(rawBody, r.Header.Get("x-paystack-signature")) {
		log.Printf("Paystack card webhook rejected: invalid signature")
		writeText(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	var payload struct {
		Event string `json:"event"`
		Data  struct {
			Reference string      `json:"reference"`
			Amount    json.Number `json:"amount"`
			Currency  string      `json:"currency"`
		} `json:"data"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(rawBody)))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		writeText(w, http.StatusBadRequest, "Parse error")
		return
	}
	if payload.Event == "charge.success" {
		amount, err := card.PaystackMinorAmount(payload.Data.Amount)
		if err != nil || strings.TrimSpace(payload.Data.Reference) == "" {
			writeText(w, http.StatusBadRequest, "Parse error")
			return
		}
		backend, ok := s.backend.(cardPaymentStore)
		if !ok {
			writeText(w, http.StatusServiceUnavailable, "Card payment processing is not configured")
			return
		}
		if _, err := backend.ProcessPaystackPaymentSuccess(
			r.Context(), payload.Data.Reference, amount, payload.Data.Currency,
		); err != nil {
			writeText(w, http.StatusInternalServerError, "Error processing webhook")
			return
		}
	}
	writeText(w, http.StatusOK, "OK")
}

func (s *Server) stripeCardWebhook(w http.ResponseWriter, r *http.Request) {
	if s.stripeCard == nil {
		writeText(w, http.StatusServiceUnavailable, "Stripe webhook verification is not configured")
		return
	}
	rawBody, err := readCardWebhookBody(w, r)
	if err != nil {
		writeText(w, http.StatusBadRequest, "Parse error")
		return
	}
	event, err := s.stripeCard.VerifyWebhook(string(rawBody), r.Header.Get("Stripe-Signature"))
	if errors.Is(err, card.ErrInvalidSignature) {
		log.Printf("Stripe card webhook rejected: invalid signature")
		writeText(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	if err != nil {
		writeText(w, http.StatusBadRequest, "Parse error")
		return
	}
	if event.Type == "payment_intent.succeeded" {
		backend, ok := s.backend.(cardPaymentStore)
		if !ok {
			writeText(w, http.StatusServiceUnavailable, "Card payment processing is not configured")
			return
		}
		if _, err := backend.ProcessStripePaymentSuccess(
			r.Context(), event.ObjectID, event.Amount, event.Currency,
		); err != nil {
			writeText(w, http.StatusInternalServerError, "Error processing webhook")
			return
		}
	}
	writeText(w, http.StatusOK, "OK")
}

func (s *Server) verifyPaystackCard(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticatedUser(w, r); !ok {
		return
	}
	if s.paystackCard == nil {
		writeError(w, http.StatusServiceUnavailable, "Paystack card payments are not configured")
		return
	}
	result, err := s.paystackCard.VerifyTransaction(r.Context(), r.PathValue("reference"))
	if err != nil {
		writeCardProviderError(w, err, "Unable to verify Paystack transaction")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func readCardWebhookBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	return body, nil
}

func cardDepositBlockedByAML(userID int64, amount decimal.Decimal, currency string) bool {
	amountKES := amount
	switch strings.ToUpper(strings.TrimSpace(currency)) {
	case "KES", "KSH":
	case "USD":
		amountKES = amount.Mul(decimal.NewFromInt(130))
	case "EUR":
		amountKES = amount.Mul(decimal.NewFromInt(140))
	}
	if amountKES.GreaterThanOrEqual(decimal.NewFromInt(900_000)) &&
		amountKES.LessThan(decimal.NewFromInt(1_000_000)) {
		log.Printf("AML possible structuring threshold for card deposit: userId=%d amount=%s currency=%s",
			userID, amount, currency)
	}
	if amountKES.GreaterThanOrEqual(decimal.NewFromInt(1_000_000)) {
		log.Printf("AML threshold blocked card deposit: userId=%d amount=%s currency=%s", userID, amount, currency)
		return true
	}
	return false
}

func hasWholeMinorUnit(amount decimal.Decimal) bool {
	minor := amount.Mul(decimal.NewFromInt(100))
	return minor.Equal(minor.Truncate(0))
}

func toMinorUnitInt64(amount decimal.Decimal) (int64, bool) {
	minor := amount.Mul(decimal.NewFromInt(100))
	if !minor.Equal(minor.Truncate(0)) {
		return 0, false
	}
	value := minor.IntPart()
	return value, decimal.NewFromInt(value).Equal(minor)
}

func newPaystackCardReference() (string, error) {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return "NPY-PS-" + strings.ToUpper(hex.EncodeToString(random[:])), nil
}

func cardString(value any) string {
	if value == nil {
		return ""
	}
	valueString, _ := value.(string)
	return strings.TrimSpace(valueString)
}

func timeNowUnixMilli() int64 {
	return time.Now().UnixMilli()
}

func writeCardProviderError(w http.ResponseWriter, err error, message string) {
	status := http.StatusBadGateway
	switch {
	case errors.Is(err, card.ErrNotConfigured):
		status = http.StatusServiceUnavailable
	case errors.Is(err, card.ErrInvalidRequest):
		status = http.StatusBadRequest
	}
	writeError(w, status, message)
}

func writeCardStoreError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeFinancialError(w, err)
		return
	}
	log.Printf("card payment persistence failed: %v", err)
	writeError(w, http.StatusInternalServerError, "Unable to record card payment")
}
