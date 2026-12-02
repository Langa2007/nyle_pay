package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nyle/nylepay/internal/dto"
	"github.com/nyle/nylepay/internal/identity"
	"github.com/nyle/nylepay/internal/store"
	custodywallet "github.com/nyle/nylepay/internal/wallet"
)

const maxIdentitySelfieBytes = 5 << 20

type identitySubmission struct {
	DocumentType   string `json:"documentType"`
	DocumentNumber string `json:"documentNumber"`
	Country        string `json:"country"`
	SelfieBase64   string `json:"selfieBase64"`
}

func (s *Server) createCryptoWallet(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.ownedUser(w, r)
	if !ok {
		return
	}
	backend, ok := s.backend.(cryptoWalletBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Crypto wallet storage is not configured")
		return
	}
	if s.encryptionSecretKey == "" {
		writeError(w, http.StatusServiceUnavailable, "Crypto wallet encryption is not configured")
		return
	}
	key, err := custodywallet.CreateCustodyKey(s.encryptionSecretKey)
	if err != nil {
		if errors.Is(err, custodywallet.ErrInvalidEncryptionSecret) {
			writeError(w, http.StatusServiceUnavailable, "A 32-byte crypto wallet encryption key is required")
			return
		}
		log.Printf("crypto wallet key creation failed for user %d: %v", userID, err)
		writeError(w, http.StatusInternalServerError, "Unable to create crypto wallet")
		return
	}
	result, err := backend.CreateCryptoWallet(r.Context(), userID, key.Address, key.EncryptedPrivateKey)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusBadRequest, "User not found")
			return
		}
		log.Printf("crypto wallet persistence failed for user %d: %v", userID, err)
		writeError(w, http.StatusInternalServerError, "Unable to create crypto wallet")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/wallet/") {
		writeJSON(w, http.StatusOK, result)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Crypto wallet created successfully", result))
}

func (s *Server) verifyIdentity(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.ownedUser(w, r)
	if !ok {
		return
	}
	submission, err := readIdentitySubmission(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	submission, err = validateIdentitySubmission(submission)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.submitIdentity(w, r, userID, submission, false)
}

func (s *Server) submitIdentity(
	w http.ResponseWriter,
	r *http.Request,
	userID int64,
	submission identitySubmission,
	rawResponse bool,
) {
	writeFailure := func(status int, message string) {
		if rawResponse {
			writeJSON(w, status, map[string]string{"error": message})
			return
		}
		writeError(w, status, message)
	}
	writeSuccess := func(message string, data map[string]any) {
		if rawResponse {
			writeJSON(w, http.StatusOK, data)
			return
		}
		writeJSON(w, http.StatusOK, dto.Ok(message, data))
	}

	user, err := s.backend.UserByID(r.Context(), userID)
	if err != nil {
		writeFailure(http.StatusBadRequest, "User not found")
		return
	}
	if strings.EqualFold(user.KycStatus, "VERIFIED") {
		writeSuccess("Identity already verified", map[string]any{
			"status":    "ALREADY_VERIFIED",
			"kycStatus": "VERIFIED",
		})
		return
	}
	if strings.EqualFold(user.KycStatus, "PENDING") && user.KycReference != "" {
		writeSuccess("Identity verification is already processing", map[string]any{
			"status":       "PENDING",
			"jobReference": user.KycReference,
			"message":      "KYC submitted. You will be notified once verification is complete.",
		})
		return
	}
	if s.identityProvider == nil {
		writeFailure(http.StatusServiceUnavailable, "Identity verification is not configured")
		return
	}
	backendStore, ok := s.backend.(identitySubmissionBackend)
	if !ok {
		writeFailure(http.StatusServiceUnavailable, "Identity verification storage is not configured")
		return
	}
	jobReference, err := s.identityProvider.Submit(
		r.Context(), userID, submission.DocumentType, submission.DocumentNumber,
		submission.Country, submission.SelfieBase64,
	)
	if err != nil {
		if errors.Is(err, identity.ErrSmileDisabled) || errors.Is(err, identity.ErrSmileNotConfigured) {
			writeFailure(http.StatusServiceUnavailable, "Identity verification is not configured")
			return
		}
		log.Printf("identity verification submission failed for user %d: %v", userID, err)
		writeFailure(http.StatusBadGateway, "Identity verification provider could not process the request")
		return
	}
	jobReference = strings.TrimSpace(jobReference)
	if jobReference == "" {
		writeFailure(http.StatusBadGateway, "Identity verification provider returned an invalid response")
		return
	}
	if err := backendStore.SaveKYCSubmission(r.Context(), userID, "SMILE_IDENTITY", jobReference); err != nil {
		if errors.Is(err, store.ErrKYCAlreadyVerified) {
			writeSuccess("Identity already verified", map[string]any{
				"status":    "ALREADY_VERIFIED",
				"kycStatus": "VERIFIED",
			})
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			writeFailure(http.StatusBadRequest, "User not found")
			return
		}
		log.Printf("identity verification status could not be saved for user %d: %v", userID, err)
		writeFailure(http.StatusInternalServerError, "Unable to save identity verification status")
		return
	}
	writeSuccess(
		"Identity verification submitted for processing",
		map[string]any{
			"status":       "PENDING",
			"jobReference": jobReference,
			"message":      "KYC submitted. You will be notified once verification is complete.",
		},
	)
}

func readIdentitySubmission(w http.ResponseWriter, r *http.Request) (identitySubmission, error) {
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		r.Body = http.MaxBytesReader(w, r.Body, (maxIdentitySelfieBytes*4/3)+(1<<20))
		decoder := json.NewDecoder(r.Body)
		var submission identitySubmission
		if err := decoder.Decode(&submission); err != nil {
			return identitySubmission{}, errors.New("Invalid identity verification request")
		}
		var extra any
		if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
			return identitySubmission{}, errors.New("Invalid identity verification request")
		}
		return submission, nil
	}
	query := r.URL.Query()
	country := query.Get("country")
	if country == "" {
		country = "KE"
	}
	return identitySubmission{
		DocumentType:   query.Get("documentType"),
		DocumentNumber: query.Get("documentNumber"),
		Country:        country,
		SelfieBase64:   query.Get("selfieBase64"),
	}, nil
}

func validateIdentitySubmission(submission identitySubmission) (identitySubmission, error) {
	submission.DocumentType = strings.ToUpper(strings.TrimSpace(submission.DocumentType))
	switch submission.DocumentType {
	case "ID":
		submission.DocumentType = "NATIONAL_ID"
	case "DRIVER_LICENSE":
		submission.DocumentType = "DRIVERS_LICENSE"
	case "NATIONAL_ID", "PASSPORT", "DRIVERS_LICENSE":
	default:
		return identitySubmission{}, errors.New("documentType must be ID, PASSPORT, or DRIVER_LICENSE")
	}

	submission.DocumentNumber = strings.TrimSpace(submission.DocumentNumber)
	if submission.DocumentNumber == "" || !utf8.ValidString(submission.DocumentNumber) ||
		utf8.RuneCountInString(submission.DocumentNumber) > 100 {
		return identitySubmission{}, errors.New("A valid documentNumber is required")
	}
	for _, character := range submission.DocumentNumber {
		if unicode.IsControl(character) {
			return identitySubmission{}, errors.New("A valid documentNumber is required")
		}
	}

	submission.Country = strings.ToUpper(strings.TrimSpace(submission.Country))
	if submission.Country == "" {
		submission.Country = "KE"
	}
	if len(submission.Country) != 2 || submission.Country[0] < 'A' || submission.Country[0] > 'Z' ||
		submission.Country[1] < 'A' || submission.Country[1] > 'Z' {
		return identitySubmission{}, errors.New("country must be a two-letter ISO country code")
	}
	if err := validateSelfie(submission.SelfieBase64); err != nil {
		return identitySubmission{}, err
	}
	return submission, nil
}

func validateSelfie(image string) error {
	if image == "" {
		return nil
	}
	encoded := image
	if strings.HasPrefix(strings.ToLower(image), "data:") {
		header, data, ok := strings.Cut(image, ",")
		header = strings.ToLower(header)
		if !ok || !strings.HasPrefix(header, "data:image/") || !strings.Contains(header, ";base64") {
			return errors.New("selfieBase64 must contain a base64-encoded image")
		}
		encoded = data
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(encoded)
	}
	if err != nil || len(decoded) == 0 || len(decoded) > maxIdentitySelfieBytes {
		return fmt.Errorf("selfieBase64 must encode an image no larger than %d bytes", maxIdentitySelfieBytes)
	}
	return nil
}
