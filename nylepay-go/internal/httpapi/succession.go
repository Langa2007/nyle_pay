package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/nyle/nylepay/internal/dto"
	"github.com/nyle/nylepay/internal/mpesa"
	"github.com/nyle/nylepay/internal/store"
)

type nextOfKinBackend interface {
	SetNextOfKin(context.Context, int64, store.NextOfKin) error
	NextOfKin(context.Context, int64) (store.NextOfKin, error)
}

type successionBackend interface {
	CreateSuccessionClaim(context.Context, store.SuccessionClaimInput) error
	SuccessionClaimsByClaimant(context.Context, int64) ([]map[string]any, error)
	ListSuccessionClaims(context.Context, int, int, string) ([]store.SuccessionClaim, int64, error)
	ReviewSuccessionClaim(context.Context, int64, int64, string, string, bool, bool) error
	SettleSuccessionClaim(context.Context, int64, int64, string) error
}

func (s *Server) setNextOfKin(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	userID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || userID <= 0 {
		writeError(w, http.StatusBadRequest, "Invalid user ID")
		return
	}
	if user.ID != userID {
		writeError(w, http.StatusForbidden, "Access denied.")
		return
	}
	backend, ok := s.backend.(nextOfKinBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Next-of-kin services are not available")
		return
	}
	var request struct {
		Name         string `json:"name"`
		Phone        string `json:"phone"`
		Relationship string `json:"relationship"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	phone, err := mpesa.NormalizePhoneNumber(request.Phone)
	if err != nil {
		writeError(w, http.StatusBadRequest, "A valid Kenyan phone number is required")
		return
	}
	if err := backend.SetNextOfKin(r.Context(), user.ID, store.NextOfKin{
		Name: request.Name, Phone: phone, Relationship: request.Relationship,
	}); err != nil {
		if errors.Is(err, store.ErrInvalidNextOfKin) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		log.Printf("save next-of-kin details for user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to save next-of-kin details")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok[any]("Next-of-kin details saved", nil))
}

func (s *Server) getNextOfKin(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	userID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || userID <= 0 {
		writeError(w, http.StatusBadRequest, "Invalid user ID")
		return
	}
	if user.ID != userID {
		writeError(w, http.StatusForbidden, "Access denied.")
		return
	}
	backend, ok := s.backend.(nextOfKinBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Next-of-kin services are not available")
		return
	}
	relative, err := backend.NextOfKin(r.Context(), user.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "Next-of-kin details not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "Unable to retrieve next-of-kin details")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Next-of-kin details retrieved", relative))
}

func (s *Server) createSuccessionClaim(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	if !user.EmailVerified {
		writeError(w, http.StatusForbidden, "A verified email is required to submit a succession claim")
		return
	}
	backend, ok := s.backend.(successionBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Succession claim services are not available")
		return
	}
	var request struct {
		AccountNumber               string `json:"accountNumber"`
		Relationship                string `json:"relationship"`
		DeathCertificateReference   string `json:"deathCertificateReference"`
		SuccessionDocumentReference string `json:"successionDocumentReference"`
		PayoutMethod                string `json:"payoutMethod"`
		PayoutDestination           string `json:"payoutDestination"`
		BankCode                    string `json:"bankCode"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	if !store.IsNylePayAccountNumber(strings.ToUpper(strings.TrimSpace(request.AccountNumber))) {
		writeError(w, http.StatusBadRequest, "A valid NylePay account number is required")
		return
	}
	if err := backend.CreateSuccessionClaim(r.Context(), store.SuccessionClaimInput{
		ClaimantUserID: user.ID, TargetAccountNumber: request.AccountNumber,
		Relationship:                request.Relationship,
		DeathCertificateReference:   request.DeathCertificateReference,
		SuccessionDocumentReference: request.SuccessionDocumentReference,
		PayoutMethod:                request.PayoutMethod, PayoutDestination: request.PayoutDestination,
		BankCode: request.BankCode,
	}); err != nil {
		writeSuccessionError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, dto.Ok[any](
		"Succession claim submitted for compliance review", nil,
	))
}

func (s *Server) mySuccessionClaims(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	backend, ok := s.backend.(successionBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Succession claim services are not available")
		return
	}
	claims, err := backend.SuccessionClaimsByClaimant(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to retrieve succession claims")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Succession claims retrieved", claims))
}

func (s *Server) complianceOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := s.authenticatedUser(w, r)
		if !ok {
			return
		}
		if !strings.EqualFold(user.Role, "COMPLIANCE") {
			writeError(w, http.StatusForbidden, "Compliance access required.")
			return
		}
		auditor, ok := s.backend.(interface {
			RecordComplianceAccess(context.Context, int64, string, string, string, string, string) error
		})
		if !ok {
			writeError(w, http.StatusServiceUnavailable, "Compliance audit logging is not available")
			return
		}
		if err := auditor.RecordComplianceAccess(
			r.Context(), user.ID, r.Method, r.URL.Path, r.URL.Query().Get("purpose"),
			r.RemoteAddr, r.UserAgent(),
		); err != nil {
			writeError(w, http.StatusServiceUnavailable, "Unable to record compliance access")
			return
		}
		next(w, r)
	}
}

func (s *Server) complianceSuccessionClaims(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.backend.(successionBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Succession claim services are not available")
		return
	}
	page, size, valid := adminPageParams(w, r, 20)
	if !valid {
		return
	}
	claims, total, err := backend.ListSuccessionClaims(
		r.Context(), page, size, r.URL.Query().Get("status"),
	)
	if err != nil {
		writeSuccessionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Succession claims retrieved", map[string]any{
		"content": claims, "page": page, "size": size,
		"totalElements": total, "totalPages": successionPageCount(total, size),
	}))
}

func (s *Server) reviewSuccessionClaim(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	claimID, err := strconv.ParseInt(r.PathValue("claimId"), 10, 64)
	if err != nil || claimID <= 0 {
		writeError(w, http.StatusBadRequest, "Invalid succession claim ID")
		return
	}
	var request struct {
		Decision                    string `json:"decision"`
		Notes                       string `json:"notes"`
		DeathCertificateVerified    bool   `json:"deathCertificateVerified"`
		SuccessionDocumentsVerified bool   `json:"successionDocumentsVerified"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	backend, ok := s.backend.(successionBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Succession claim services are not available")
		return
	}
	if err := backend.ReviewSuccessionClaim(
		r.Context(), claimID, user.ID, request.Decision, request.Notes,
		request.DeathCertificateVerified, request.SuccessionDocumentsVerified,
	); err != nil {
		writeSuccessionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok[any]("Succession claim review recorded", nil))
}

func (s *Server) settleSuccessionClaim(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	claimID, err := strconv.ParseInt(r.PathValue("claimId"), 10, 64)
	if err != nil || claimID <= 0 {
		writeError(w, http.StatusBadRequest, "Invalid succession claim ID")
		return
	}
	var request struct {
		PayoutReference string `json:"payoutReference"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	backend, ok := s.backend.(successionBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Succession claim services are not available")
		return
	}
	if err := backend.SettleSuccessionClaim(
		r.Context(), claimID, user.ID, request.PayoutReference,
	); err != nil {
		writeSuccessionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok[any](
		"Manual payout recorded; account number retired and account closed", nil,
	))
}

func writeSuccessionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "Succession claim not found")
	case errors.Is(err, store.ErrSuccessionEvidenceUnverified),
		errors.Is(err, store.ErrUnverifiedBeneficiary),
		errors.Is(err, store.ErrInvalidSuccessionClaim),
		errors.Is(err, store.ErrInvalidSuccessionReview),
		errors.Is(err, store.ErrInvalidSuccessionSettlement),
		errors.Is(err, store.ErrInvalidSuccessionStatus):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrSuccessionClaimantIneligible):
		writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, store.ErrSuccessionClaimExists),
		errors.Is(err, store.ErrSuccessionClaimState),
		errors.Is(err, store.ErrSuccessionAccountIneligible),
		errors.Is(err, store.ErrSuccessionBalanceNotCleared):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrSuccessionLegalHold):
		writeError(w, http.StatusLocked, err.Error())
	default:
		log.Printf("succession request failed: %v", err)
		writeError(w, http.StatusInternalServerError, "Unable to process succession request")
	}
}

func successionPageCount(total int64, size int) int {
	if total == 0 || size <= 0 {
		return 0
	}
	return int((total + int64(size) - 1) / int64(size))
}
