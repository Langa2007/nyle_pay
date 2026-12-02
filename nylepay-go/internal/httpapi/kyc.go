package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/nyle/nylepay/internal/identity"
	"github.com/nyle/nylepay/internal/store"
)

const (
	defaultKYCMonthlyLimitKES = int64(70000)
	maxKYCWebhookPayloadBytes = 2 << 20
)

type kycSubmitRequest struct {
	IDType       string `json:"idType"`
	IDNumber     string `json:"idNumber"`
	Country      string `json:"country"`
	SelfieBase64 string `json:"selfieBase64"`
}

func (s *Server) kycStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	status := user.KycStatus
	if status == "" {
		status = "NONE"
	}
	provider := user.KycProvider
	verifiedAt := ""
	if user.KycVerifiedAt != nil {
		verifiedAt = user.KycVerifiedAt.Format("2006-01-02T15:04:05.999999999")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"kycStatus":    status,
		"kycProvider":  provider,
		"verifiedAt":   verifiedAt,
		"monthlyLimit": defaultKYCMonthlyLimitKES,
	})
}

func (s *Server) submitKYC(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, (maxIdentitySelfieBytes*4/3)+(1<<20))
	decoder := json.NewDecoder(r.Body)
	var request kycSubmitRequest
	if err := decoder.Decode(&request); err != nil {
		writeKYCError(w, http.StatusBadRequest, "Invalid KYC submission request")
		return
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		writeKYCError(w, http.StatusBadRequest, "Invalid KYC submission request")
		return
	}
	if strings.TrimSpace(request.IDType) == "" || strings.TrimSpace(request.IDNumber) == "" {
		writeKYCError(w, http.StatusBadRequest, "idType and idNumber are required")
		return
	}
	submission, err := validateIdentitySubmission(identitySubmission{
		DocumentType:   request.IDType,
		DocumentNumber: request.IDNumber,
		Country:        request.Country,
		SelfieBase64:   request.SelfieBase64,
	})
	if err != nil {
		writeKYCError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.submitIdentity(w, r, user.ID, submission, true)
}

func (s *Server) kycWebhook(w http.ResponseWriter, r *http.Request) {
	verifier, ok := s.identityProvider.(identity.SmileWebhookVerifier)
	if !ok {
		writeKYCError(w, http.StatusServiceUnavailable, "KYC webhook verification is not configured")
		return
	}
	if !verifier.VerifyWebhook(
		r.Header.Get("Response-Timestamp"),
		r.Header.Get("Response-Signature"),
	) {
		writeKYCError(w, http.StatusUnauthorized, "Invalid KYC webhook signature")
		return
	}
	backend, ok := s.backend.(kycWebhookBackend)
	if !ok {
		writeKYCError(w, http.StatusServiceUnavailable, "KYC result storage is not configured")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxKYCWebhookPayloadBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.UseNumber()
	var payload map[string]any
	if err := decoder.Decode(&payload); err != nil || payload == nil {
		writeKYCError(w, http.StatusBadRequest, "Invalid KYC webhook payload")
		return
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		writeKYCError(w, http.StatusBadRequest, "Invalid KYC webhook payload")
		return
	}

	jobReference := firstNonEmpty(
		webhookString(payload["SmileJobID"]),
		webhookString(payload["job_id"]),
		webhookString(payload["jobId"]),
		r.Header.Get("smileid-job-id"),
	)
	if jobReference == "" {
		writeKYCError(w, http.StatusBadRequest, "KYC webhook is missing a job reference")
		return
	}
	resultCode := firstNonEmpty(
		webhookString(payload["ResultCode"]),
		webhookString(payload["result_code"]),
	)
	verified := resultCode == "1220" || resultCode == "0810" ||
		strings.EqualFold(webhookString(payload["Actions"]), "true")
	if err := backend.ProcessKYCResult(r.Context(), jobReference, verified); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeKYCError(w, http.StatusNotFound, "KYC submission not found")
			return
		}
		log.Printf("KYC result could not be saved: %v", err)
		writeKYCError(w, http.StatusInternalServerError, "Unable to save KYC result")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "OK")
}

func writeKYCError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func webhookString(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(typed)
	default:
		return ""
	}
}
