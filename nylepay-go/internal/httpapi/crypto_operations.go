package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/cex"
	"github.com/nyle/nylepay/internal/chain"
	"github.com/nyle/nylepay/internal/config"
	"github.com/nyle/nylepay/internal/dto"
	"github.com/nyle/nylepay/internal/flutterwave"
	"github.com/nyle/nylepay/internal/mpesa"
	"github.com/nyle/nylepay/internal/secretstore"
	"github.com/nyle/nylepay/internal/store"
	custodywallet "github.com/nyle/nylepay/internal/wallet"
	"github.com/shopspring/decimal"
)

const maxCryptoWebhookBody = 64 << 10

type onChainWithdrawalRequest struct {
	UserID          int64           `json:"userId"`
	Asset           string          `json:"asset"`
	Amount          decimal.Decimal `json:"amount"`
	Chain           string          `json:"chain"`
	DestinationType string          `json:"destinationType"`
	Destination     string          `json:"destination"`
}

func (s *Server) ConfigureCryptoOperations(cryptoSettings config.CryptoConfig, cexSettings config.CEXConfig) {
	if cryptoSettings.MinConfirmations <= 0 {
		cryptoSettings.MinConfirmations = 6
	}
	s.cryptoConfig = cryptoSettings
	s.cryptoCEXConfig = cexSettings
	s.cryptoTrading = cex.NewTradingClient(cexSettings, cryptoSettings, nil)
}

func (s *Server) cryptoDepositAddress(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedQueryUser(w, r)
	if !ok {
		return
	}
	asset := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("asset")))
	chainName := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("chain")))
	if !validCryptoAsset(asset) || !validCryptoChain(chainName) {
		writeError(w, http.StatusBadRequest, "A supported asset and EVM chain are required")
		return
	}
	backend, ok := s.cryptoOperationsBackend(w)
	if !ok {
		return
	}
	wallet, err := backend.CryptoWalletByUserChain(r.Context(), user.ID, chainName)
	if errors.Is(err, store.ErrNotFound) {
		if s.encryptionSecretKey == "" {
			writeError(w, http.StatusServiceUnavailable, "Crypto wallet encryption is not configured")
			return
		}
		key, keyErr := custodywallet.CreateCustodyKey(s.encryptionSecretKey)
		if keyErr != nil {
			writeError(w, http.StatusServiceUnavailable, "Crypto wallet encryption is not configured")
			return
		}
		if _, err := backend.CreateCryptoWallet(r.Context(), user.ID, key.Address, key.EncryptedPrivateKey); err != nil {
			log.Printf("crypto deposit address creation failed for user %d: %v", user.ID, err)
			writeError(w, http.StatusInternalServerError, "Unable to retrieve deposit address")
			return
		}
		wallet, err = backend.CryptoWalletByUserChain(r.Context(), user.ID, chainName)
	}
	if err != nil {
		log.Printf("crypto deposit address lookup failed for user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to retrieve deposit address")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Deposit address retrieved", map[string]string{
		"asset": asset, "chain": chainName, "address": wallet.Address,
	}))
}

func (s *Server) cryptoSwap(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedQueryUser(w, r)
	if !ok {
		return
	}
	fromAsset := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("fromAsset")))
	toAsset := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("toAsset")))
	amount, err := parseAmount(r.URL.Query().Get("amount"))
	if err != nil || !validSwapAsset(fromAsset) || !validSwapAsset(toAsset) || fromAsset == toAsset {
		writeError(w, http.StatusBadRequest, "Valid source and destination assets and a positive amount are required")
		return
	}
	s.executeCryptoSwap(w, r, user.ID, fromAsset, toAsset, amount, "Swap successful", false)
}

func (s *Server) exchangeRate(w http.ResponseWriter, r *http.Request) {
	from := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("from")))
	to := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("to")))
	if !validSwapAsset(from) || !validSwapAsset(to) || from == to {
		writeError(w, http.StatusBadRequest, "Valid, different source and destination assets are required")
		return
	}
	if s.cryptoTrading == nil {
		writeError(w, http.StatusServiceUnavailable, "Crypto exchange operations are not configured")
		return
	}
	rate, err := s.cryptoTrading.ExchangeRate(r.Context(), from, to)
	if err != nil {
		log.Printf("exchange rate lookup failed for %s/%s: %v", from, to, err)
		writeError(w, http.StatusBadGateway, "Unable to retrieve exchange rate")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Current exchange rate retrieved successfully", map[string]any{
		"from": from, "to": to, "rate": rate,
	}))
}

func (s *Server) exchangeSwap(w http.ResponseWriter, r *http.Request) {
	var request struct {
		From   string          `json:"from"`
		To     string          `json:"to"`
		Amount decimal.Decimal `json:"amount"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	fromAsset := strings.ToUpper(strings.TrimSpace(request.From))
	toAsset := strings.ToUpper(strings.TrimSpace(request.To))
	if !request.Amount.IsPositive() || !validSwapAsset(fromAsset) ||
		!validSwapAsset(toAsset) || fromAsset == toAsset {
		writeError(w, http.StatusBadRequest, "Valid source and destination assets and a positive amount are required")
		return
	}
	s.executeCryptoSwap(
		w, r, user.ID, fromAsset, toAsset, request.Amount,
		"Crypto Swap executed successfully", true,
	)
}

func (s *Server) executeCryptoSwap(
	w http.ResponseWriter,
	r *http.Request,
	userID int64,
	fromAsset, toAsset string,
	amount decimal.Decimal,
	successMessage string,
	includeTransactionCode bool,
) {
	if s.cryptoTrading == nil {
		writeError(w, http.StatusServiceUnavailable, "Crypto exchange operations are not configured")
		return
	}
	if s.cryptoConfig.LiveMode &&
		(strings.TrimSpace(s.cryptoConfig.BinanceAPIKey) == "" || strings.TrimSpace(s.cryptoConfig.BinanceAPISecret) == "") {
		writeError(w, http.StatusServiceUnavailable, "Crypto exchange live credentials are not configured")
		return
	}
	backend, ok := s.cryptoOperationsBackend(w)
	if !ok {
		return
	}
	rate, err := s.cryptoTrading.ExchangeRate(r.Context(), fromAsset, toAsset)
	if err != nil {
		log.Printf("crypto exchange rate lookup failed for user %d: %v", userID, err)
		writeError(w, http.StatusBadGateway, "Unable to retrieve a current exchange rate")
		return
	}
	clientOrderID, err := cryptoClientOrderID(userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to create crypto swap")
		return
	}
	reservation, err := backend.ReserveCryptoSwap(r.Context(), store.CryptoSwapReservation{
		UserID: userID, FromAsset: fromAsset, ToAsset: toAsset, Amount: amount, ClientOrderID: clientOrderID,
	})
	if err != nil {
		writeFinancialError(w, err)
		return
	}
	side := "BUY"
	if toAsset == "USDT" || toAsset == "USD" || toAsset == "KSH" {
		side = "SELL"
	}
	symbol := toAsset + fromAsset
	quantity := amount.Sub(amount.Mul(decimal.RequireFromString("0.002"))).Mul(rate)
	if side == "SELL" {
		symbol = fromAsset + toAsset
		quantity = amount.Sub(amount.Mul(decimal.RequireFromString("0.002")))
	}
	order, err := s.cryptoTrading.PlaceMarketOrder(r.Context(), symbol, side, quantity.String(), clientOrderID)
	if err != nil {
		if errors.Is(err, cex.ErrOrderRejected) {
			if refundErr := backend.FailCryptoSwap(r.Context(), userID, clientOrderID, "Binance rejected the market order"); refundErr != nil {
				log.Printf("crypto swap refund failed for transaction %d: %v", reservation.ID, refundErr)
				writeError(w, http.StatusInternalServerError, "Swap failed; balance reconciliation is required")
				return
			}
			writeError(w, http.StatusBadGateway, "Binance did not fill the market order")
			return
		}
		if markErr := backend.MarkCryptoSwapProcessing(r.Context(), userID, clientOrderID); markErr != nil {
			log.Printf("crypto swap state update failed for transaction %d: %v", reservation.ID, markErr)
		}
		writeError(w, http.StatusBadGateway, "Swap submission could not be confirmed; check transaction history before retrying")
		return
	}
	if err := backend.MarkCryptoSwapProcessing(r.Context(), userID, clientOrderID); err != nil {
		log.Printf("crypto swap state update failed for transaction %d: %v", reservation.ID, err)
		writeError(w, http.StatusServiceUnavailable, "Swap was accepted but ledger settlement is pending reconciliation")
		return
	}
	spent, received, settlementRate, err := cryptoSwapAmounts(
		order, s.cryptoConfig.LiveMode, side, amount, rate,
	)
	if err != nil {
		log.Printf("crypto swap fill could not be reconciled for transaction %d: %v", reservation.ID, err)
		writeError(w, http.StatusServiceUnavailable, "Swap was accepted but ledger settlement is pending reconciliation")
		return
	}
	transaction, output, err := backend.CompleteCryptoSwap(
		r.Context(), userID, clientOrderID, toAsset, spent, received,
	)
	if err != nil {
		log.Printf("crypto swap settlement failed for transaction %d: %v", reservation.ID, err)
		writeError(w, http.StatusServiceUnavailable, "Swap was accepted but ledger settlement is pending reconciliation")
		return
	}
	status := "SUCCESS"
	if stringValue(order["status"]) == "SIMULATED_SUCCESS" {
		status = "SIMULATED"
	}
	if includeTransactionCode {
		successMessage += ". Transaction Code: " + transaction.TransactionCode
	}
	writeJSON(w, http.StatusOK, dto.Ok(successMessage, map[string]any{
		"status": status, "transactionId": transaction.ID, "transactionCode": transaction.TransactionCode,
		"from": fromAsset, "to": toAsset, "input": amount, "output": output, "rate": settlementRate,
		"binanceOrderId": order["orderId"], "clientOrderId": clientOrderID,
	}))
}

func (s *Server) cryptoWithdrawToCEX(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedQueryUser(w, r)
	if !ok {
		return
	}
	asset := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("asset")))
	amount, err := parseAmount(r.URL.Query().Get("amount"))
	destination := strings.TrimSpace(r.URL.Query().Get("destinationAddress"))
	network := strings.TrimSpace(r.URL.Query().Get("network"))
	if err != nil || !validCryptoAsset(asset) || len(destination) < 20 || len(destination) > 512 {
		writeError(w, http.StatusBadRequest, "A supported asset, positive amount, and valid destination address are required")
		return
	}
	if !strings.EqualFold(user.KycStatus, "VERIFIED") {
		writeError(w, http.StatusBadRequest, "Complete KYC before withdrawing crypto")
		return
	}
	if s.cryptoTrading == nil {
		writeError(w, http.StatusServiceUnavailable, "Crypto exchange withdrawals are not configured")
		return
	}
	if s.cryptoConfig.LiveMode &&
		(strings.TrimSpace(s.cryptoConfig.BinanceAPIKey) == "" || strings.TrimSpace(s.cryptoConfig.BinanceAPISecret) == "") {
		writeError(w, http.StatusServiceUnavailable, "Crypto exchange live credentials are not configured")
		return
	}
	backend, ok := s.cryptoOperationsBackend(w)
	if !ok {
		return
	}
	transaction, err := backend.ReserveCryptoWithdrawal(r.Context(), user.ID, asset, amount, destination)
	if err != nil {
		writeFinancialError(w, err)
		return
	}
	result, err := s.cryptoTrading.Withdraw(r.Context(), asset, amount, destination, network)
	if err != nil {
		if errors.Is(err, cex.ErrWithdrawalRejected) {
			if _, refundErr := backend.UpdateCryptoWithdrawal(
				r.Context(), user.ID, transaction.ID, "FAILED", "", "Binance rejected the withdrawal",
			); refundErr != nil {
				log.Printf("crypto withdrawal refund failed for transaction %d: %v", transaction.ID, refundErr)
				writeError(w, http.StatusInternalServerError, "Withdrawal failed; balance reconciliation is required")
				return
			}
			writeError(w, http.StatusBadGateway, "Binance rejected the withdrawal")
			return
		}
		if _, stateErr := backend.UpdateCryptoWithdrawal(
			r.Context(), user.ID, transaction.ID, "PROCESSING", transaction.ExternalID, "",
		); stateErr != nil {
			log.Printf("crypto withdrawal state update failed for transaction %d: %v", transaction.ID, stateErr)
		}
		writeError(w, http.StatusBadGateway, "Withdrawal submission could not be confirmed; check transaction status before retrying")
		return
	}
	reference := stringValue(result["txHash"])
	if reference == "" {
		reference = stringValue(result["id"])
	}
	if reference == "" || reference == "SIMULATED_WITHDRAWAL" {
		reference, err = cryptoClientOrderID(user.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Unable to record crypto withdrawal")
			return
		}
		if !s.cryptoConfig.LiveMode {
			reference = "SIMULATED_" + reference
		}
	}
	transaction, err = backend.UpdateCryptoWithdrawal(r.Context(), user.ID, transaction.ID, "COMPLETED", reference, "")
	if err != nil {
		log.Printf("crypto withdrawal settlement failed for transaction %d: %v", transaction.ID, err)
		writeError(w, http.StatusServiceUnavailable, "Withdrawal was accepted but ledger settlement is pending reconciliation")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Withdrawal initiated. Transaction Code: "+transaction.TransactionCode, map[string]any{
		"userId": user.ID, "transactionId": transaction.ID, "transactionCode": transaction.TransactionCode,
		"asset": asset, "amount": amount, "destination": destination, "status": transaction.Status, "txHash": reference,
	}))
}

func (s *Server) cryptoDepositWebhook(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(s.cryptoConfig.WebhookSecret) == "" {
		http.Error(w, "Crypto webhook verification is not configured", http.StatusServiceUnavailable)
		return
	}
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, maxCryptoWebhookBody+1))
	if err != nil {
		http.Error(w, "Unable to read webhook body", http.StatusBadRequest)
		return
	}
	if len(rawBody) > maxCryptoWebhookBody {
		http.Error(w, "Webhook body is too large", http.StatusRequestEntityTooLarge)
		return
	}
	if !verifyCryptoWebhookSignature(s.cryptoConfig.WebhookSecret, r.Header.Get("X-Signature"), rawBody) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	payload, err := parseCryptoDepositWebhook(rawBody)
	if err != nil {
		http.Error(w, "Error: "+err.Error(), http.StatusBadRequest)
		return
	}
	backend, ok := s.cryptoOperationsBackend(w)
	if !ok {
		return
	}
	transaction, found, err := backend.ProcessOnChainDeposit(r.Context(), store.OnChainDepositInput{
		Address: payload.Address, TransactionHash: payload.TransactionHash,
		Asset: payload.Asset, Chain: payload.Chain, Amount: payload.Amount,
		Confirmations: payload.Confirmations, MinimumConfirmations: s.cryptoConfig.MinConfirmations,
	})
	if err != nil {
		log.Printf("crypto deposit webhook processing failed: %v", err)
		http.Error(w, "Error: unable to process deposit", http.StatusBadRequest)
		return
	}
	if !found {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "Address not registered — ignored")
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "Deposit processed: status="+transaction.Status)
}

func (s *Server) confirmCryptoDeposit(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	txHash := strings.TrimSpace(r.PathValue("txHash"))
	backend, ok := s.cryptoOperationsBackend(w)
	if !ok {
		return
	}
	transaction, err := backend.CryptoDepositByHash(r.Context(), user.ID, txHash)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Transaction not found for the authenticated user")
		return
	}
	if transaction.Status == "COMPLETED" {
		writeJSON(w, http.StatusOK, dto.Ok("Deposit confirmed", map[string]any{
			"transactionId": transaction.ID, "status": transaction.Status,
			"amount": transaction.Amount, "currency": transaction.Currency,
		}))
		return
	}
	chainName := strings.TrimPrefix(strings.ToUpper(transaction.Provider), "ONCHAIN_")
	client, err := chain.NewClient(chainName, s.cryptoConfig, nil)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Chain RPC is not configured")
		return
	}
	confirmations, err := client.Confirmations(r.Context(), txHash)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Unable to verify on-chain confirmations")
		return
	}
	confirmed, err := backend.ConfirmOnChainDeposit(
		r.Context(), user.ID, txHash, int(confirmations), s.cryptoConfig.MinConfirmations,
	)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Deposit confirmed", map[string]any{
		"transactionId": confirmed.ID, "status": confirmed.Status,
		"amount": confirmed.Amount, "currency": confirmed.Currency,
	}))
}

func (s *Server) initiateOnChainWithdrawal(w http.ResponseWriter, r *http.Request) {
	var request onChainWithdrawalRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if !s.requirePaymentUser(w, r, request.UserID) {
		return
	}
	request.Asset = strings.ToUpper(strings.TrimSpace(request.Asset))
	request.Chain = strings.ToUpper(strings.TrimSpace(request.Chain))
	request.DestinationType = strings.ToUpper(strings.TrimSpace(request.DestinationType))
	request.Destination = strings.TrimSpace(request.Destination)
	if !validCryptoAsset(request.Asset) || !validCryptoChain(request.Chain) || request.Amount.Sign() <= 0 {
		writeError(w, http.StatusBadRequest, "A supported asset, chain, and positive amount are required")
		return
	}
	switch request.DestinationType {
	case "WALLET":
		if err := chain.ValidateAddress(request.Destination); err != nil {
			writeError(w, http.StatusBadRequest, "Invalid destination address")
			return
		}
	case "MPESA":
		if _, err := mpesa.NormalizePhoneNumber(request.Destination); err != nil {
			writeError(w, http.StatusBadRequest, "Invalid M-Pesa destination")
			return
		}
	case "BANK":
		if request.Destination == "" || len(request.Destination) > 128 {
			writeError(w, http.StatusBadRequest, "A valid bank destination is required")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "Destination type must be WALLET, MPESA, or BANK")
		return
	}
	backend, ok := s.cryptoOperationsBackend(w)
	if !ok {
		return
	}
	transaction, err := backend.InitiateOnChainWithdrawal(r.Context(), store.OnChainWithdrawalInput{
		UserID: request.UserID, Asset: request.Asset, Amount: request.Amount, Chain: request.Chain,
		DestinationType: request.DestinationType, Destination: request.Destination,
	})
	if err != nil {
		writeFinancialError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Withdrawal initiated — awaiting confirmation", map[string]any{
		"transactionId": transaction.ID, "status": transaction.Status, "amount": transaction.Amount,
		"asset": transaction.Currency, "chain": request.Chain, "destinationType": request.DestinationType,
		"destination":  request.Destination,
		"instructions": fmt.Sprintf("Call POST /api/crypto/withdraw/%d/confirm to dispatch.", transaction.ID),
	}))
}

func (s *Server) confirmOnChainWithdrawal(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	transactionID, err := strconv.ParseInt(r.PathValue("transactionId"), 10, 64)
	if err != nil || transactionID <= 0 {
		writeError(w, http.StatusBadRequest, "Invalid transaction ID")
		return
	}
	backend, ok := s.cryptoOperationsBackend(w)
	if !ok {
		return
	}
	pending, err := backend.OnChainWithdrawalByID(r.Context(), user.ID, transactionID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Withdrawal not found for the authenticated user")
		return
	}
	metadata := map[string]string{}
	if json.Unmarshal([]byte(pending.Metadata), &metadata) != nil {
		writeError(w, http.StatusInternalServerError, "Stored withdrawal details are invalid")
		return
	}
	chainName := strings.ToUpper(metadata["chain"])
	asset := strings.ToUpper(metadata["asset"])
	destination := metadata["destination"]
	destinationType := strings.ToUpper(metadata["destinationType"])
	if !validCryptoChain(chainName) || !validCryptoAsset(asset) || destination == "" {
		writeError(w, http.StatusInternalServerError, "Stored withdrawal details are incomplete")
		return
	}
	if s.cryptoConfig.LiveMode && destinationType == "WALLET" {
		if _, err := chain.NewClient(chainName, s.cryptoConfig, nil); err != nil {
			if _, refundErr := backend.UpdateOnChainWithdrawal(r.Context(), user.ID, transactionID, "FAILED", "", "Chain RPC is not configured"); refundErr != nil {
				log.Printf("on-chain withdrawal refund failed for transaction %d: %v", transactionID, refundErr)
			}
			writeError(w, http.StatusServiceUnavailable, "Chain RPC is not configured")
			return
		}
	}
	transaction, err := backend.ClaimOnChainWithdrawal(r.Context(), user.ID, transactionID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	txHash := ""
	switch {
	case !s.cryptoConfig.LiveMode:
		txHash, err = cryptoClientOrderID(user.ID)
		if err == nil {
			txHash = "SIMULATED_TX_" + txHash
		}
	case destinationType == "WALLET":
		txHash, err = s.broadcastOnChainWithdrawal(r.Context(), backend, user.ID, chainName, asset, destination, pending.Amount)
	case destinationType == "MPESA":
		txHash, err = s.dispatchOnChainMpesa(r.Context(), destination, asset, pending.Amount)
	case destinationType == "BANK":
		txHash, err = s.dispatchOnChainBank(r.Context(), destination, asset, pending.Amount)
	default:
		err = errors.New("unsupported withdrawal destination type")
	}
	if err != nil {
		if txHash != "" {
			updated, stateErr := backend.UpdateOnChainWithdrawal(r.Context(), user.ID, transactionID, "PROCESSING", txHash, "")
			if stateErr != nil {
				log.Printf("on-chain withdrawal pending state update failed for transaction %d: %v", transactionID, stateErr)
			}
			writeJSON(w, http.StatusAccepted, dto.Ok("Dispatch status is being reconciled", map[string]any{
				"transactionId": transactionID, "status": updated.Status, "txHash": txHash,
			}))
			return
		}
		if isDefinitiveOnChainDispatchFailure(err) {
			if _, refundErr := backend.UpdateOnChainWithdrawal(r.Context(), user.ID, transactionID, "FAILED", "", "Provider rejected the withdrawal"); refundErr != nil {
				log.Printf("on-chain withdrawal refund failed for transaction %d: %v", transactionID, refundErr)
			}
			writeError(w, http.StatusBadGateway, "Withdrawal dispatch failed; the reserved amount was refunded")
			return
		}
		log.Printf("on-chain withdrawal dispatch outcome is uncertain for transaction %d: %v", transactionID, err)
		writeJSON(w, http.StatusAccepted, dto.Ok("Dispatch status is being reconciled", map[string]any{
			"transactionId": transactionID, "status": transaction.Status,
		}))
		return
	}
	updated, err := backend.UpdateOnChainWithdrawal(r.Context(), user.ID, transactionID, "PROCESSING", txHash, "")
	if err != nil {
		log.Printf("on-chain withdrawal settlement failed for transaction %d: %v", transactionID, err)
		writeError(w, http.StatusServiceUnavailable, "Withdrawal was dispatched but ledger status is pending reconciliation")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Withdrawal dispatched", map[string]any{
		"transactionId": updated.ID, "status": updated.Status, "txHash": updated.ExternalID,
		"note": "Status remains PROCESSING until the chain or payout provider confirms finality.",
	}))
}

func (s *Server) onChainWithdrawalStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	transactionID, err := strconv.ParseInt(r.PathValue("transactionId"), 10, 64)
	if err != nil || transactionID <= 0 {
		writeError(w, http.StatusBadRequest, "Invalid transaction ID")
		return
	}
	backend, ok := s.cryptoOperationsBackend(w)
	if !ok {
		return
	}
	transaction, err := backend.OnChainWithdrawalByID(r.Context(), user.ID, transactionID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Withdrawal not found for the authenticated user")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Status fetched", map[string]any{
		"transactionId": transaction.ID, "status": transaction.Status,
		"amount": transaction.Amount, "asset": transaction.Currency, "txHash": transaction.ExternalID,
	}))
}

func (s *Server) broadcastOnChainWithdrawal(
	ctx context.Context,
	backend cryptoOperationsBackend,
	userID int64,
	chainName, asset, destination string,
	amount decimal.Decimal,
) (string, error) {
	if s.encryptionSecretKey == "" {
		return "", errors.New("crypto wallet encryption is not configured")
	}
	client, err := chain.NewClient(chainName, s.cryptoConfig, nil)
	if err != nil {
		return "", err
	}
	wallet, err := backend.CryptoWalletByUserChain(ctx, userID, chainName)
	if err != nil {
		return "", err
	}
	privateKey, err := secretstore.DecryptAESGCM(s.encryptionSecretKey, wallet.EncryptedPrivateKey)
	if err != nil {
		return "", errors.New("custody wallet key could not be decrypted")
	}
	defer clear(privateKey)
	return client.SendTransfer(ctx, privateKey, destination, asset, amount)
}

func (s *Server) dispatchOnChainMpesa(
	ctx context.Context,
	destination, asset string,
	amount decimal.Decimal,
) (string, error) {
	provider, ok := s.mpesa.(mpesaB2CProvider)
	if !ok {
		return "", errors.New("M-Pesa payout provider is not configured")
	}
	phone, err := mpesa.NormalizePhoneNumber(destination)
	if err != nil {
		return "", err
	}
	result, err := provider.InitiateB2C(ctx, phone, amount.Mul(estimateKesRate(asset)), "NylePay Crypto -> M-Pesa")
	if err != nil {
		return "", err
	}
	if reference := providerReference(result, "ConversationID", "OriginatorConversationID"); reference != "" {
		return reference, nil
	}
	return "MPESA_" + strconv.FormatInt(time.Now().UnixNano(), 10), nil
}

func (s *Server) dispatchOnChainBank(
	ctx context.Context,
	destination, asset string,
	amount decimal.Decimal,
) (string, error) {
	if s.bankProvider == nil {
		return "", errors.New("bank payout provider is not configured")
	}
	parts := strings.SplitN(destination, ":", 2)
	bankCode, accountNumber := "KCB", strings.TrimSpace(destination)
	if len(parts) == 2 {
		bankCode, accountNumber = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	}
	if bankCode == "" || accountNumber == "" {
		return "", errors.New("bank code and account number are required")
	}
	reference, err := cryptoClientOrderID(0)
	if err != nil {
		return "", err
	}
	result, err := s.bankProvider.InitiateTransfer(ctx, flutterwave.TransferRequest{
		AccountNumber: accountNumber, BankCode: bankCode,
		Amount: amount.Mul(estimateKesRate(asset)), Currency: "KES",
		Narration: "NylePay Crypto Withdrawal", Reference: "CRYPTO_" + reference,
		CallbackURL: s.bankCallbackURL,
	})
	if err != nil {
		return "", err
	}
	if ref := providerReference(result, "reference", "id"); ref != "" {
		return ref, nil
	}
	return "BANK_" + reference, nil
}

func (s *Server) cryptoOperationsBackend(w http.ResponseWriter) (cryptoOperationsBackend, bool) {
	backend, ok := s.backend.(cryptoOperationsBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Crypto operations storage is not configured")
		return nil, false
	}
	return backend, true
}

func verifyCryptoWebhookSignature(secret, provided string, body []byte) bool {
	provided = strings.TrimSpace(provided)
	provided = strings.TrimPrefix(strings.ToLower(provided), "sha256=")
	signature, err := hex.DecodeString(provided)
	if err != nil || len(signature) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return hmac.Equal(signature, mac.Sum(nil))
}

type cryptoDepositWebhook struct {
	Address         string          `json:"toAddress"`
	TransactionHash string          `json:"txHash"`
	Asset           string          `json:"asset"`
	Chain           string          `json:"chain"`
	Amount          json.RawMessage `json:"amount"`
	Confirmations   int             `json:"confirmations"`
}

func parseCryptoDepositWebhook(body []byte) (store.OnChainDepositInput, error) {
	var payload cryptoDepositWebhook
	if err := json.Unmarshal(body, &payload); err != nil {
		return store.OnChainDepositInput{}, errors.New("invalid JSON payload")
	}
	amountString := strings.TrimSpace(string(payload.Amount))
	if strings.HasPrefix(amountString, `"`) {
		if err := json.Unmarshal(payload.Amount, &amountString); err != nil {
			return store.OnChainDepositInput{}, errors.New("invalid deposit amount")
		}
	}
	amount, err := decimal.NewFromString(amountString)
	if err != nil || amount.Sign() <= 0 {
		return store.OnChainDepositInput{}, errors.New("deposit amount must be positive")
	}
	payload.Address = strings.TrimSpace(payload.Address)
	payload.TransactionHash = strings.TrimSpace(payload.TransactionHash)
	payload.Asset = strings.ToUpper(strings.TrimSpace(payload.Asset))
	payload.Chain = strings.ToUpper(strings.TrimSpace(payload.Chain))
	if chain.ValidateAddress(payload.Address) != nil || !validCryptoChain(payload.Chain) ||
		!validCryptoAsset(payload.Asset) || len(payload.TransactionHash) != 66 ||
		!strings.HasPrefix(strings.ToLower(payload.TransactionHash), "0x") ||
		payload.Confirmations < 0 {
		return store.OnChainDepositInput{}, errors.New("invalid deposit event fields")
	}
	if _, err := hex.DecodeString(payload.TransactionHash[2:]); err != nil {
		return store.OnChainDepositInput{}, errors.New("invalid transaction hash")
	}
	return store.OnChainDepositInput{
		Address: payload.Address, TransactionHash: payload.TransactionHash,
		Asset: payload.Asset, Chain: payload.Chain, Amount: amount,
		Confirmations: payload.Confirmations,
	}, nil
}

func isDefinitiveOnChainDispatchFailure(err error) bool {
	return errors.Is(err, chain.ErrRPCRejected) ||
		errors.Is(err, chain.ErrNotConfigured) ||
		errors.Is(err, chain.ErrUnsupportedAsset) ||
		errors.Is(err, chain.ErrUnsupportedChain) ||
		mpesa.IsDefinitiveB2CFailure(err) ||
		errors.Is(err, flutterwave.ErrDisabled) ||
		errors.Is(err, flutterwave.ErrNotConfigured) ||
		errors.Is(err, flutterwave.ErrInvalidRequest) ||
		errors.Is(err, flutterwave.ErrRejected)
}

func cryptoClientOrderID(userID int64) (string, error) {
	random := make([]byte, 6)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return fmt.Sprintf("NYL_%d_%s", userID, hex.EncodeToString(random)), nil
}

func cryptoSwapAmounts(
	order map[string]any,
	liveMode bool,
	side string,
	reservedAmount, quotedRate decimal.Decimal,
) (decimal.Decimal, decimal.Decimal, decimal.Decimal, error) {
	if !liveMode {
		spent := reservedAmount.Sub(reservedAmount.Mul(decimal.RequireFromString("0.002")))
		return spent, spent.Mul(quotedRate), quotedRate, nil
	}
	executed, err := decimal.NewFromString(stringValue(order["executedQty"]))
	if err != nil || !executed.IsPositive() {
		return decimal.Zero, decimal.Zero, decimal.Zero, errors.New("Binance returned an invalid executed quantity")
	}
	quote, err := decimal.NewFromString(stringValue(order["cummulativeQuoteQty"]))
	if err != nil || !quote.IsPositive() {
		return decimal.Zero, decimal.Zero, decimal.Zero, errors.New("Binance returned an invalid quote quantity")
	}
	var spent, received decimal.Decimal
	if strings.EqualFold(side, "BUY") {
		spent, received = quote, executed
	} else if strings.EqualFold(side, "SELL") {
		spent, received = executed, quote
	} else {
		return decimal.Zero, decimal.Zero, decimal.Zero, errors.New("invalid Binance order side")
	}
	if spent.GreaterThan(reservedAmount) {
		return decimal.Zero, decimal.Zero, decimal.Zero, errors.New("Binance spent more than the reserved input")
	}
	return spent, received, received.Div(spent), nil
}

func estimateKesRate(asset string) decimal.Decimal {
	switch strings.ToUpper(asset) {
	case "USDT", "USDC":
		return decimal.RequireFromString("129.5")
	case "DAI":
		return decimal.NewFromInt(129)
	case "ETH":
		return decimal.NewFromInt(450000)
	default:
		return decimal.RequireFromString("129.5")
	}
}

func validCryptoChain(value string) bool {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "ETHEREUM", "POLYGON", "ARBITRUM", "BASE":
		return true
	default:
		return false
	}
}

func validCryptoAsset(value string) bool {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "ETH", "USDT", "USDC", "DAI":
		return true
	default:
		return false
	}
}

func validSwapAsset(value string) bool {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "ETH", "BTC", "USDT", "USDC", "DAI", "USD", "KSH":
		return true
	default:
		return false
	}
}

func providerReference(result map[string]any, keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(stringValue(result[key])); value != "" && value != "<nil>" {
			return value
		}
	}
	return ""
}

func stringValue(value any) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}
