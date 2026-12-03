package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"net/mail"
	"net/url"
	"strings"

	"github.com/nyle/nylepay/internal/dto"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/secretstore"
	"github.com/nyle/nylepay/internal/store"
)

type businessRegistrationRequest struct {
	BusinessName     string `json:"businessName"`
	BusinessEmail    string `json:"businessEmail"`
	WebhookURL       string `json:"webhookUrl"`
	SettlementMethod string `json:"settlementMethod"`
	SettlementPhone  string `json:"settlementPhone"`
	BankName         string `json:"bankName"`
	BankAccount      string `json:"bankAccount"`
}

func (s *Server) businessMe(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	merchant, keys, ok := s.getBusinessWorkspace(w, r, user)
	if !ok {
		return
	}
	accountNumber := user.AccountNumber
	result := map[string]any{
		"userId":        user.ID,
		"email":         user.Email,
		"fullName":      user.FullName,
		"accountNumber": accountNumber,
		"emailVerified": user.EmailVerified,
		"businessId":    merchant.ID,
		"businessName":  "Sandbox Workspace",
		"apiKeys":       keys,
	}
	writeJSON(w, http.StatusOK, dto.Ok("Business session ready", result))
}

func (s *Server) sandboxKeys(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	_, keys, ok := s.getBusinessWorkspace(w, r, user)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Sandbox API keys ready", keys))
}

func (s *Server) getBusinessWorkspace(
	w http.ResponseWriter,
	r *http.Request,
	user models.User,
) (models.Merchant, map[string]any, bool) {
	backend, ok := s.backend.(businessAccessBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Business workspace storage is not configured")
		return models.Merchant{}, nil, false
	}
	if len([]byte(s.encryptionSecretKey)) < 32 {
		writeError(w, http.StatusServiceUnavailable, "A 32-byte encryption key is required for business credentials")
		return models.Merchant{}, nil, false
	}

	publicKey, err := randomCredential("npy_test_pk_")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to create sandbox credentials")
		return models.Merchant{}, nil, false
	}
	rawSecretKey, err := randomCredential("npy_test_sk_")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to create sandbox credentials")
		return models.Merchant{}, nil, false
	}
	webhookSecret, err := randomCredential("npy_test_whsec_")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to create sandbox credentials")
		return models.Merchant{}, nil, false
	}
	encryptedSecretKey, err := secretstore.EncryptAESGCM(s.encryptionSecretKey, []byte(rawSecretKey))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to protect sandbox credentials")
		return models.Merchant{}, nil, false
	}
	merchant, err := backend.GetOrCreateSandboxWorkspace(
		r.Context(), user.ID, user.Email, publicKey, encryptedSecretKey, webhookSecret,
	)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "Authenticated user not found")
			return models.Merchant{}, nil, false
		}
		log.Printf("business workspace lookup failed for user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to retrieve business workspace")
		return models.Merchant{}, nil, false
	}
	keys, err := businessAPIKeyPayload(merchant, "", s.encryptionSecretKey)
	if err != nil {
		log.Printf("business credential decryption failed for user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to retrieve business credentials")
		return models.Merchant{}, nil, false
	}
	return merchant, keys, true
}

func (s *Server) registerBusiness(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	var request businessRegistrationRequest
	if !decodeBody(w, r, &request) {
		return
	}
	request.BusinessName = strings.TrimSpace(request.BusinessName)
	if request.BusinessName == "" || len([]rune(request.BusinessName)) > 255 {
		writeError(w, http.StatusBadRequest, "businessName is required and must be at most 255 characters")
		return
	}
	request.BusinessEmail = strings.TrimSpace(request.BusinessEmail)
	if request.BusinessEmail == "" {
		request.BusinessEmail = user.Email
	}
	parsedEmail, err := mail.ParseAddress(request.BusinessEmail)
	if err != nil {
		writeError(w, http.StatusBadRequest, "businessEmail must be a valid email address")
		return
	}
	request.BusinessEmail = parsedEmail.Address
	request.WebhookURL = strings.TrimSpace(request.WebhookURL)
	if request.WebhookURL != "" {
		parsedURL, err := url.ParseRequestURI(request.WebhookURL)
		if err != nil || parsedURL.Scheme != "https" || parsedURL.Host == "" ||
			parsedURL.User != nil || parsedURL.Fragment != "" {
			writeError(w, http.StatusBadRequest, "webhookUrl must be an HTTPS URL")
			return
		}
	}
	request.SettlementMethod = strings.ToUpper(strings.TrimSpace(request.SettlementMethod))
	if request.SettlementMethod == "" {
		request.SettlementMethod = "MPESA"
	}
	request.SettlementPhone = strings.TrimSpace(request.SettlementPhone)
	request.BankName = strings.TrimSpace(request.BankName)
	request.BankAccount = strings.TrimSpace(request.BankAccount)

	backend, ok := s.backend.(businessAccessBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Business workspace storage is not configured")
		return
	}
	if len([]byte(s.encryptionSecretKey)) < 32 {
		writeError(w, http.StatusServiceUnavailable, "A 32-byte encryption key is required for business credentials")
		return
	}
	if !s.requireStepUpOTP(w, r, user, "PRODUCTION_CREDENTIALS") {
		return
	}
	publicKey, err := randomCredential("npy_pub_")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to create production credentials")
		return
	}
	rawSecretKey, err := randomCredential("npy_sec_")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to create production credentials")
		return
	}
	webhookSecret, err := randomCredential("")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to create production credentials")
		return
	}
	encryptedSecretKey, err := secretstore.EncryptAESGCM(s.encryptionSecretKey, []byte(rawSecretKey))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to protect production credentials")
		return
	}
	merchant, secretVisible, err := backend.RegisterBusiness(r.Context(), user.ID, store.BusinessRegistrationInput{
		BusinessName:          request.BusinessName,
		BusinessEmail:         request.BusinessEmail,
		WebhookURL:            request.WebhookURL,
		SettlementMethod:      request.SettlementMethod,
		SettlementPhone:       request.SettlementPhone,
		SettlementBankName:    request.BankName,
		SettlementBankAccount: request.BankAccount,
		PublicKey:             publicKey,
		EncryptedSecretKey:    encryptedSecretKey,
		WebhookSecret:         webhookSecret,
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusBadRequest, "User not found")
			return
		}
		log.Printf("business profile save failed for user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to save business profile")
		return
	}
	result, err := businessAPIKeyPayload(merchant, secretVisibleValue(secretVisible, rawSecretKey), s.encryptionSecretKey)
	if err != nil {
		log.Printf("business credential response failed for user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to retrieve business credentials")
		return
	}
	result["settlementMethod"] = request.SettlementMethod
	if secretVisible {
		result["message"] = "Production credentials generated. Keep the secret key safe."
	} else {
		result["message"] = "Production activation profile updated."
	}
	writeJSON(w, http.StatusOK, dto.Ok("Business activation profile saved", result))
}

func businessAPIKeyPayload(
	merchant models.Merchant,
	visibleSecret, encryptionSecret string,
) (map[string]any, error) {
	secretVisible := visibleSecret != "" || strings.EqualFold(merchant.Status, "SANDBOX")
	payload := map[string]any{
		"merchantId":       merchant.ID,
		"businessId":       merchant.ID,
		"publicKey":        merchant.PublicKey,
		"status":           merchant.Status,
		"kycStatus":        merchant.KycStatus,
		"hasSecretKey":     merchant.EncryptedSecretKey != "",
		"hasWebhookSecret": merchant.WebhookSecret != "",
		"mode":             "LIVE",
	}
	if strings.EqualFold(merchant.Status, "SANDBOX") {
		payload["mode"] = "SANDBOX"
	}
	if secretVisible {
		if visibleSecret == "" {
			secretKey, err := secretstore.DecryptAESGCM(encryptionSecret, merchant.EncryptedSecretKey)
			if err != nil {
				return nil, err
			}
			visibleSecret = string(secretKey)
			clear(secretKey)
		}
		payload["secretKey"] = visibleSecret
		if merchant.WebhookSecret != "" {
			payload["webhookSecret"] = merchant.WebhookSecret
		}
	}
	return payload, nil
}

func secretVisibleValue(visible bool, secret string) string {
	if !visible {
		return ""
	}
	return secret
}

func randomCredential(prefix string) (string, error) {
	entropy := make([]byte, 16)
	if _, err := rand.Read(entropy); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(entropy), nil
}
