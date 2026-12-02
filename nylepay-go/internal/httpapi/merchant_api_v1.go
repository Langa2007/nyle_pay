package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"regexp"
	"strings"

	"github.com/nyle/nylepay/internal/dto"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/mpesa"
	"github.com/nyle/nylepay/internal/secretstore"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

const (
	sandboxMerchantBalance = "250000.00"
	sandboxMerchantMax     = "100000"
)

var merchantAPIPhonePattern = regexp.MustCompile(`^2547[0-9]{8}$`)

type versionedMerchantBackend interface {
	MerchantAPIKeyCandidates(context.Context) ([]models.Merchant, error)
	ReserveMerchantAPITransfer(context.Context, int64, decimal.Decimal, string, string) (models.Transaction, error)
	CompleteMerchantAPITransfer(context.Context, int64, map[string]any, bool) error
}

type merchantAPIHandler func(http.ResponseWriter, *http.Request, models.Merchant)

type merchantAPIChargeRequest struct {
	Amount    json.RawMessage `json:"amount"`
	Method    string          `json:"method"`
	Phone     string          `json:"phone"`
	Reference string          `json:"reference"`
}

type merchantAPITransferRequest struct {
	Amount          json.RawMessage `json:"amount"`
	DestinationType string          `json:"destinationType"`
	DestinationID   string          `json:"destinationId"`
}

func (s *Server) merchantAPIOnly(next merchantAPIHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		merchant, ok := s.authenticateMerchantAPIKey(w, r)
		if !ok {
			return
		}
		next(w, r, merchant)
	})
}

func (s *Server) authenticateMerchantAPIKey(w http.ResponseWriter, r *http.Request) (models.Merchant, bool) {
	backend, ok := s.backend.(versionedMerchantBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Merchant API authentication storage is not configured")
		return models.Merchant{}, false
	}
	if len([]byte(s.encryptionSecretKey)) < 32 {
		writeError(w, http.StatusServiceUnavailable, "Merchant API authentication is not configured")
		return models.Merchant{}, false
	}

	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		writeError(w, http.StatusUnauthorized,
			"Missing or invalid Authorization header. Expected Bearer npy_sec_... or Bearer npy_test_sk_...")
		return models.Merchant{}, false
	}
	rawKey := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
	sandboxKey := strings.HasPrefix(rawKey, "npy_test_sk_") && len(rawKey) <= 64
	productionKey := strings.HasPrefix(rawKey, "npy_sec_") && len(rawKey) <= 64
	if !sandboxKey && !productionKey {
		writeError(w, http.StatusUnauthorized,
			"Missing or invalid Authorization header. Expected Bearer npy_sec_... or Bearer npy_test_sk_...")
		return models.Merchant{}, false
	}

	merchants, err := backend.MerchantAPIKeyCandidates(r.Context())
	if err != nil {
		log.Printf("merchant API credential lookup failed: %v", err)
		writeError(w, http.StatusServiceUnavailable, "Unable to authenticate merchant API key")
		return models.Merchant{}, false
	}

	var authenticated models.Merchant
	found := false
	for _, merchant := range merchants {
		secret, err := secretstore.DecryptAESGCM(s.encryptionSecretKey, merchant.EncryptedSecretKey)
		if err != nil {
			log.Printf("merchant API credential decryption failed for merchant %d: %v", merchant.ID, err)
			continue
		}
		matches := subtle.ConstantTimeCompare(secret, []byte(rawKey)) == 1
		clear(secret)
		modeMatches := (sandboxKey && strings.EqualFold(merchant.Status, "SANDBOX")) ||
			(productionKey && strings.EqualFold(merchant.Status, "ACTIVE"))
		if matches && modeMatches {
			authenticated = merchant
			found = true
		}
	}
	if !found {
		writeError(w, http.StatusUnauthorized, "Invalid or inactive Merchant API Key.")
		return models.Merchant{}, false
	}
	return authenticated, true
}

func (s *Server) versionedMerchantBalance(w http.ResponseWriter, _ *http.Request, merchant models.Merchant) {
	mode := "LIVE"
	pending := json.Number(merchant.PendingSettlement.String())
	if strings.EqualFold(merchant.Status, "SANDBOX") {
		mode = "SANDBOX"
		pending = json.Number(sandboxMerchantBalance)
	}
	writeJSON(w, http.StatusOK, dto.Ok("Balance retrieved", map[string]any{
		"merchantId":        merchant.ID,
		"mode":              mode,
		"currency":          merchant.SettlementCurrency,
		"pendingSettlement": pending,
	}))
}

func (s *Server) versionedMerchantCharge(w http.ResponseWriter, r *http.Request, merchant models.Merchant) {
	var request merchantAPIChargeRequest
	if !decodeBody(w, r, &request) {
		return
	}
	amount, err := merchantAPIAmount(request.Amount)
	if err != nil {
		writeError(w, http.StatusBadRequest, "A valid amount is required")
		return
	}
	method := strings.TrimSpace(request.Method)
	if method == "" {
		method = "MPESA"
	}
	reference := strings.TrimSpace(request.Reference)
	if reference == "" {
		reference, err = randomCredential("")
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Unable to create charge reference")
			return
		}
	}

	if strings.EqualFold(merchant.Status, "SANDBOX") {
		if err := validateSandboxMerchantAmount(amount); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		providerReference, err := randomCredential("SBX-")
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Unable to create sandbox charge reference")
			return
		}
		writeJSON(w, http.StatusOK, dto.Ok("Sandbox charge simulated", map[string]any{
			"reference": reference,
			"status":    "SUCCEEDED",
			"mode":      "SANDBOX",
			"method":    method,
			"amount":    json.Number(amount.String()),
			"providerData": map[string]any{
				"providerReference": "SBX-" + strings.ToUpper(providerReference[4:20]),
				"message":           "No real money moved",
			},
		}))
		return
	}

	if amount.Sign() <= 0 {
		writeError(w, http.StatusBadRequest, "Amount must be greater than zero.")
		return
	}
	if amount.Ceil().GreaterThan(decimal.NewFromInt(math.MaxInt32)) {
		writeError(w, http.StatusBadRequest, "Amount exceeds the supported M-Pesa limit.")
		return
	}
	if !strings.EqualFold(method, "MPESA") {
		writeError(w, http.StatusBadRequest, "Unsupported charge method: "+method)
		return
	}
	phone := strings.TrimSpace(request.Phone)
	if !merchantAPIPhonePattern.MatchString(phone) {
		writeError(w, http.StatusBadRequest, "Invalid Safaricom phone number.")
		return
	}
	if s.mpesa == nil {
		writeError(w, http.StatusServiceUnavailable, "M-Pesa charge service is not configured")
		return
	}
	providerResponse, err := s.mpesa.InitiateSTKPush(r.Context(), phone, amount.Ceil(), reference)
	if err != nil {
		log.Printf("merchant API charge initiation failed for merchant %d: %v", merchant.ID, err)
		writeError(w, http.StatusBadGateway, "Failed to initiate charge.")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Charge initiated", map[string]any{
		"reference":    reference,
		"status":       "PENDING",
		"providerData": providerResponse,
	}))
}

func (s *Server) versionedMerchantTransfer(w http.ResponseWriter, r *http.Request, merchant models.Merchant) {
	var request merchantAPITransferRequest
	if !decodeBody(w, r, &request) {
		return
	}
	amount, err := merchantAPIAmount(request.Amount)
	if err != nil {
		writeError(w, http.StatusBadRequest, "A valid amount is required")
		return
	}
	destinationType := strings.TrimSpace(request.DestinationType)
	if destinationType == "" {
		destinationType = "MPESA"
	}
	destination := strings.TrimSpace(request.DestinationID)

	if strings.EqualFold(merchant.Status, "SANDBOX") {
		if err := validateSandboxMerchantAmount(amount); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		reference, err := randomCredential("SBX-TRF-")
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Unable to create sandbox transfer reference")
			return
		}
		if destination == "" {
			destination = "sandbox-destination"
		}
		writeJSON(w, http.StatusOK, dto.Ok("Sandbox transfer simulated", map[string]any{
			"status":          "COMPLETED",
			"mode":            "SANDBOX",
			"amount":          json.Number(amount.String()),
			"destinationType": destinationType,
			"destination":     destination,
			"reference":       "SBX-TRF-" + strings.ToUpper(reference[8:20]),
			"message":         "No real money moved",
		}))
		return
	}

	if amount.Sign() <= 0 {
		writeError(w, http.StatusBadRequest, "Amount must be greater than zero.")
		return
	}
	if !strings.EqualFold(destinationType, "MPESA") {
		writeError(w, http.StatusBadRequest, "Unsupported destination type: "+destinationType)
		return
	}
	if destination == "" {
		writeError(w, http.StatusBadRequest, "destinationId required for MPESA transfer.")
		return
	}
	normalizedDestination, err := mpesa.NormalizePhoneNumber(destination)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid M-Pesa destination number.")
		return
	}
	payoutAmount := amount.Floor()
	if payoutAmount.Sign() <= 0 {
		writeError(w, http.StatusBadRequest, "Transfer amount must be at least one KES.")
		return
	}

	backend, ok := s.backend.(versionedMerchantBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Merchant transfer storage is not configured")
		return
	}
	provider, ok := s.mpesa.(mpesaB2CProvider)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "M-Pesa payout service is not configured")
		return
	}
	reference, err := randomCredential("NYP-API-TRF-")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to create transfer reference")
		return
	}
	transaction, err := backend.ReserveMerchantAPITransfer(
		r.Context(), merchant.ID, amount, reference, normalizedDestination,
	)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrInsufficientFunds):
			writeError(w, http.StatusBadRequest, "Insufficient settlement balance for transfer.")
		case errors.Is(err, store.ErrMerchantTransferCurrency):
			writeError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, store.ErrInactiveAccount):
			writeError(w, http.StatusForbidden, "Merchant account is not active.")
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "Merchant account not found.")
		default:
			log.Printf("merchant API transfer reservation failed for merchant %d: %v", merchant.ID, err)
			writeError(w, http.StatusInternalServerError, "Failed to execute transfer.")
		}
		return
	}

	providerResponse, err := provider.InitiateB2C(r.Context(), normalizedDestination, payoutAmount, "NylePay API Transfer")
	if err != nil {
		if !mpesa.IsDefinitiveB2CFailure(err) {
			if persistErr := backend.CompleteMerchantAPITransfer(r.Context(), transaction.ID, map[string]any{
				"initiationPending": true,
			}, false); persistErr != nil {
				log.Printf("merchant API transfer status update failed for transaction %d: %v", transaction.ID, persistErr)
			}
			writeMerchantAPITransferAccepted(w, http.StatusAccepted, amount, destination)
			return
		}
		if persistErr := backend.CompleteMerchantAPITransfer(r.Context(), transaction.ID, map[string]any{
			"reason": "M-Pesa rejected the transfer initiation",
		}, true); persistErr != nil {
			log.Printf("merchant API transfer release failed for transaction %d: %v", transaction.ID, persistErr)
			writeMerchantAPITransferAccepted(w, http.StatusAccepted, amount, destination)
			return
		}
		writeError(w, http.StatusBadGateway, "Failed to execute transfer.")
		return
	}
	if responseCode := mpesaString(providerResponse["ResponseCode"]); responseCode != "" && responseCode != "0" {
		if persistErr := backend.CompleteMerchantAPITransfer(r.Context(), transaction.ID, map[string]any{
			"reason":           "M-Pesa rejected the transfer initiation",
			"providerResponse": providerResponse,
		}, true); persistErr != nil {
			log.Printf("merchant API transfer release failed for transaction %d: %v", transaction.ID, persistErr)
			writeMerchantAPITransferAccepted(w, http.StatusAccepted, amount, destination)
			return
		}
		writeError(w, http.StatusBadGateway, "Failed to execute transfer.")
		return
	}
	if err := backend.CompleteMerchantAPITransfer(r.Context(), transaction.ID, providerResponse, false); err != nil {
		log.Printf("merchant API transfer status update failed for transaction %d: %v", transaction.ID, err)
		writeMerchantAPITransferAccepted(w, http.StatusAccepted, amount, destination)
		return
	}
	writeMerchantAPITransferAccepted(w, http.StatusOK, amount, destination)
}

func merchantAPIAmount(raw json.RawMessage) (decimal.Decimal, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return decimal.Zero, errors.New("amount is required")
	}
	value := strings.TrimSpace(string(raw))
	if strings.HasPrefix(value, `"`) {
		var decoded string
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return decimal.Zero, err
		}
		value = strings.TrimSpace(decoded)
	}
	return decimal.NewFromString(value)
}

func validateSandboxMerchantAmount(amount decimal.Decimal) error {
	if amount.Sign() <= 0 {
		return errors.New("Amount must be greater than zero.")
	}
	maximum := decimal.RequireFromString(sandboxMerchantMax)
	if amount.GreaterThan(maximum) {
		return errors.New("Sandbox amount limit is KES " + sandboxMerchantMax + ".")
	}
	return nil
}

func writeMerchantAPITransferAccepted(w http.ResponseWriter, status int, amount decimal.Decimal, destination string) {
	writeJSON(w, status, dto.Ok("Transfer initiated successfully.", map[string]any{
		"status":      "PROCESSING",
		"amount":      json.Number(amount.String()),
		"destination": destination,
	}))
}
