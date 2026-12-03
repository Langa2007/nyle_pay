package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/dto"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

type adminBackend interface {
	AdminDashboardMetrics(context.Context) (map[string]any, error)
	AdminTransactions(context.Context, int, int, string) (store.AdminPage[models.Transaction], error)
	AdminUpdateTransactionStatus(context.Context, int64, string, string) error
	AdminResolveTransferReversal(context.Context, int64, string, int64, string) (map[string]any, error)
	AdminUserCount(context.Context) (int64, error)
	AdminUserDetail(context.Context, int64) (map[string]any, error)
	AdminSearchUser(context.Context, string, string) (map[string]any, error)
	AdminEraseUser(context.Context, string, string, string, string) (map[string]any, error)
	AdminTransactionRecord(context.Context, string, string, time.Time, time.Time, string, string) (map[string]any, error)
	AdminMerchantMetrics(context.Context) (map[string]any, error)
	AdminMerchants(context.Context, int, int, string) (store.AdminPage[models.Merchant], error)
	AdminMerchantDetail(context.Context, int64) (map[string]any, error)
	AdminUpdateMerchantApproval(context.Context, int64, string, string, *decimal.Decimal) (models.Merchant, error)
	AdminApplyLegalHold(context.Context, int64, string, string, string, string, *time.Time) (models.User, error)
	AdminFailedWebhooks(context.Context, int, int) (store.AdminPage[models.WebhookDeliveryLog], error)
	AdminRetryWebhook(context.Context, int64) error
}

var _ adminBackend = (*store.Postgres)(nil)

func (s *Server) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := s.authenticatedUser(w, r)
		if !ok {
			return
		}
		if !strings.EqualFold(user.Role, "ADMIN") {
			writeError(w, http.StatusForbidden, "Access denied.")
			return
		}
		auditor, ok := s.backend.(interface {
			RecordAdminAccess(context.Context, int64, string, string, string, string, string) error
		})
		if !ok {
			writeError(w, http.StatusServiceUnavailable, "Administration audit logging is not available")
			return
		}
		if err := auditor.RecordAdminAccess(
			r.Context(), user.ID, r.Method, r.URL.Path, r.URL.Query().Get("purpose"),
			r.RemoteAddr, r.UserAgent(),
		); err != nil {
			writeError(w, http.StatusServiceUnavailable, "Unable to record administration access")
			return
		}
		next(w, r)
	}
}

func (s *Server) adminStore(w http.ResponseWriter) (adminBackend, bool) {
	backend, ok := s.backend.(adminBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Administration services are not available")
		return nil, false
	}
	return backend, true
}

func (s *Server) adminMetrics(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	metrics, err := backend.AdminDashboardMetrics(r.Context())
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Metrics retrieved", metrics))
}

func (s *Server) adminTransactions(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	page, size, valid := adminPageParams(w, r, 20)
	if !valid {
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	result, err := backend.AdminTransactions(r.Context(), page, size, status)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Transactions retrieved", map[string]any{
		"content": result.Content, "totalPages": result.TotalPages,
		"totalElements": result.TotalElements, "page": page, "size": size,
	}))
}

func (s *Server) adminUpdateTransactionStatus(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	id, err := parseAdminID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid transaction ID")
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status == "" {
		writeError(w, http.StatusBadRequest, "status is required")
		return
	}
	if err := backend.AdminUpdateTransactionStatus(r.Context(), id, status, r.URL.Query().Get("notes")); err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok[any]("Transaction status updated", nil))
}

func (s *Server) adminResolveReversal(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	id, err := parseAdminID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid transaction ID")
		return
	}
	var request dto.ReversalResolutionRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.RecipientOutcome) == "" {
		writeError(w, http.StatusBadRequest, "recipientOutcome is required")
		return
	}
	result, err := backend.AdminResolveTransferReversal(
		r.Context(), id, request.RecipientOutcome, request.SupportAgentUserID, request.Notes,
	)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Reversal review recorded", result))
}

func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	total, err := backend.AdminUserCount(r.Context())
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("User aggregate retrieved", map[string]any{
		"totalUsers": total,
		"message":    "User directory listing is disabled. Use /api/admin/users/search with a specific identifier.",
	}))
}

func (s *Server) adminUserDetail(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	id, err := parseAdminID(r.PathValue("userId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid user ID")
		return
	}
	detail, err := backend.AdminUserDetail(r.Context(), id)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("User detail retrieved", detail))
}

func (s *Server) adminSearchUser(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	identifier := strings.TrimSpace(r.URL.Query().Get("identifier"))
	if identifier == "" {
		writeError(w, http.StatusBadRequest, "identifier is required")
		return
	}
	detail, err := backend.AdminSearchUser(
		r.Context(), r.URL.Query().Get("identifierType"), identifier,
	)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("User lookup completed", detail))
}

func (s *Server) adminGDPRerasure(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	var request struct {
		IdentifierType   string `json:"identifierType"`
		Identifier       string `json:"identifier"`
		RequestReference string `json:"requestReference"`
		Reason           string `json:"reason"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	result, err := backend.AdminEraseUser(
		r.Context(), request.IdentifierType, request.Identifier,
		request.RequestReference, request.Reason,
	)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("GDPR erasure recorded", result))
}

func (s *Server) adminTransactionRecord(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	startDate, err := time.Parse("2006-01-02", r.URL.Query().Get("startDate"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "startDate must be an ISO date")
		return
	}
	endDate, err := time.Parse("2006-01-02", r.URL.Query().Get("endDate"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "endDate must be an ISO date")
		return
	}
	identifier := strings.TrimSpace(r.URL.Query().Get("identifier"))
	if identifier == "" {
		writeError(w, http.StatusBadRequest, "identifier is required")
		return
	}
	purpose := strings.TrimSpace(r.URL.Query().Get("purpose"))
	if purpose == "" {
		writeError(w, http.StatusBadRequest, "purpose is required")
		return
	}
	record, err := backend.AdminTransactionRecord(
		r.Context(), r.URL.Query().Get("identifierType"), identifier,
		startDate, endDate, purpose, r.URL.Query().Get("authorityReference"),
	)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Transaction record generated", record))
}

func (s *Server) adminMerchantMetrics(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	metrics, err := backend.AdminMerchantMetrics(r.Context())
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Merchant API metrics retrieved", metrics))
}

func (s *Server) adminMerchants(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	page, size, valid := adminPageParams(w, r, 50)
	if !valid {
		return
	}
	result, err := backend.AdminMerchants(r.Context(), page, size, strings.TrimSpace(r.URL.Query().Get("status")))
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Merchants retrieved", map[string]any{
		"content": result.Content, "totalPages": result.TotalPages,
		"totalElements": result.TotalElements, "page": page, "size": size,
	}))
}

func (s *Server) adminMerchantDetail(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	id, err := parseAdminID(r.PathValue("merchantId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid merchant ID")
		return
	}
	detail, err := backend.AdminMerchantDetail(r.Context(), id)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Merchant detail retrieved", detail))
}

func (s *Server) adminMerchantApproval(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	id, err := parseAdminID(r.PathValue("merchantId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid merchant ID")
		return
	}
	var request struct {
		Status     string           `json:"status"`
		KycStatus  string           `json:"kycStatus"`
		FeePercent *decimal.Decimal `json:"feePercent"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	merchant, err := backend.AdminUpdateMerchantApproval(
		r.Context(), id, request.Status, request.KycStatus, request.FeePercent,
	)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Merchant approval updated", map[string]any{
		"merchantId": merchant.ID, "status": merchant.Status,
		"kycStatus": merchant.KycStatus, "feePercent": merchant.FeePercent,
	}))
}

func (s *Server) adminLegalHold(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	id, err := parseAdminID(r.PathValue("userId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid user ID")
		return
	}
	var request dto.LegalHoldRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.Action) == "" || strings.TrimSpace(request.Authority) == "" ||
		strings.TrimSpace(request.CourtOrderReference) == "" || strings.TrimSpace(request.Reason) == "" {
		writeError(w, http.StatusBadRequest, "action, authority, courtOrderReference and reason are required")
		return
	}
	user, err := backend.AdminApplyLegalHold(
		r.Context(), id, request.Action, request.Authority,
		request.CourtOrderReference, request.Reason, request.HoldUntil,
	)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	var holdUntil any = ""
	if user.LegalHoldUntil != nil {
		holdUntil = *user.LegalHoldUntil
	}
	writeJSON(w, http.StatusOK, dto.Ok("Account legal hold updated", map[string]any{
		"userId": user.ID, "accountStatus": user.AccountStatus,
		"authority":           user.LegalHoldAuthority,
		"courtOrderReference": user.LegalHoldReference,
		"holdUntil":           holdUntil,
	}))
}

func (s *Server) adminFailedWebhooks(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	page, size, valid := adminPageParams(w, r, 20)
	if !valid {
		return
	}
	result, err := backend.AdminFailedWebhooks(r.Context(), page, size)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Failed webhook deliveries", map[string]any{
		"content": result.Content, "totalPages": result.TotalPages,
		"totalElements": result.TotalElements, "page": page, "size": size,
	}))
}

func (s *Server) adminRetryWebhook(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.adminStore(w)
	if !ok {
		return
	}
	id, err := parseAdminID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid webhook delivery ID")
		return
	}
	if err := backend.AdminRetryWebhook(r.Context(), id); err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok[any]("Webhook retry queued for delivery log id="+strconv.FormatInt(id, 10), nil))
}

func adminPageParams(w http.ResponseWriter, r *http.Request, defaultSize int) (int, int, bool) {
	page, err := queryInt(r, "page", 0)
	if err != nil || page < 0 || page > 1_000_000 {
		writeError(w, http.StatusBadRequest, "page must be a non-negative integer")
		return 0, 0, false
	}
	size, err := queryInt(r, "size", defaultSize)
	if err != nil || size < 1 || size > 100 {
		writeError(w, http.StatusBadRequest, "size must be between 1 and 100")
		return 0, 0, false
	}
	return page, size, true
}

func parseAdminID(value string) (int64, error) {
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid id")
	}
	return id, nil
}

func writeAdminError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, store.ErrNotFound) {
		status = http.StatusNotFound
	}
	writeError(w, status, err.Error())
}
