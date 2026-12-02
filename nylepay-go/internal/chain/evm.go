package chain

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	secp256k1 "github.com/decred/dcrd/dcrec/secp256k1/v4"
	secpECDSA "github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
	"github.com/nyle/nylepay/internal/config"
	"github.com/shopspring/decimal"
	"golang.org/x/crypto/sha3"
)

var (
	ErrNotConfigured       = errors.New("chain RPC is not configured")
	ErrUnsupportedChain    = errors.New("unsupported EVM chain")
	ErrUnsupportedAsset    = errors.New("asset is not configured for this chain")
	ErrTransactionNotFound = errors.New("transaction is not yet visible on chain")
	ErrRPCRejected         = errors.New("chain RPC rejected the transaction")
	ErrWrongChain          = errors.New("chain RPC endpoint is configured for a different network")
)

const (
	nativeTransferGasLimit = uint64(21_000)
	erc20TransferGasLimit  = uint64(100_000)
)

type Client struct {
	chainID    uint64
	rpcURL     string
	contracts  map[string]string
	httpClient *http.Client
}

func NewClient(chainName string, settings config.CryptoConfig, client *http.Client) (*Client, error) {
	chainName = strings.ToUpper(strings.TrimSpace(chainName))
	chainID, ok := map[string]uint64{
		"ETHEREUM": 1,
		"POLYGON":  137,
		"ARBITRUM": 42161,
		"BASE":     8453,
	}[chainName]
	if !ok {
		return nil, ErrUnsupportedChain
	}

	rpcURL := map[string]string{
		"ETHEREUM": settings.EthereumRPCURL,
		"POLYGON":  settings.PolygonRPCURL,
		"ARBITRUM": settings.ArbitrumRPCURL,
		"BASE":     settings.BaseRPCURL,
	}[chainName]
	validatedURL, err := validateRPCURL(rpcURL)
	if err != nil {
		return nil, err
	}

	contracts := map[string]string{}
	switch chainName {
	case "ETHEREUM":
		contracts["USDT"] = "0xdAC17F958D2ee523a2206206994597C13D831ec7"
		contracts["USDC"] = "0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48"
		contracts["DAI"] = "0x6B175474E89094C44Da98b954EedeAC495271d0F"
	case "POLYGON":
		contracts["USDT"] = settings.PolygonUSDTContract
		contracts["USDC"] = settings.PolygonUSDCContract
		contracts["DAI"] = settings.PolygonDAIContract
	case "ARBITRUM":
		contracts["USDT"] = settings.ArbitrumUSDTContract
		contracts["USDC"] = settings.ArbitrumUSDCContract
		contracts["DAI"] = settings.ArbitrumDAIContract
	case "BASE":
		contracts["USDT"] = settings.BaseUSDTContract
		contracts["USDC"] = settings.BaseUSDCContract
		contracts["DAI"] = settings.BaseDAIContract
	}

	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	copy := *client
	if copy.Timeout <= 0 {
		copy.Timeout = 15 * time.Second
	}
	copy.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &Client{
		chainID:    chainID,
		rpcURL:     validatedURL,
		contracts:  contracts,
		httpClient: &copy,
	}, nil
}

func (c *Client) Confirmations(ctx context.Context, txHash string) (uint64, error) {
	if !validHash(txHash) {
		return 0, errors.New("invalid transaction hash")
	}
	var transaction struct {
		Hash        string  `json:"hash"`
		BlockNumber *string `json:"blockNumber"`
	}
	if err := c.call(ctx, "eth_getTransactionByHash", []any{txHash}, &transaction); err != nil {
		return 0, err
	}
	if transaction.Hash == "" || transaction.BlockNumber == nil {
		return 0, ErrTransactionNotFound
	}
	confirmedBlock, err := parseHexUint64(*transaction.BlockNumber)
	if err != nil {
		return 0, errors.New("RPC returned an invalid transaction block number")
	}
	var latest string
	if err := c.call(ctx, "eth_blockNumber", []any{}, &latest); err != nil {
		return 0, err
	}
	latestBlock, err := parseHexUint64(latest)
	if err != nil {
		return 0, errors.New("RPC returned an invalid latest block number")
	}
	if latestBlock < confirmedBlock {
		return 0, errors.New("RPC latest block is behind the transaction block")
	}
	return latestBlock - confirmedBlock + 1, nil
}

func (c *Client) SendTransfer(
	ctx context.Context,
	privateKeyHex []byte,
	toAddress, asset string,
	amount decimal.Decimal,
) (string, error) {
	to, err := decodeAddress(toAddress)
	if err != nil {
		return "", err
	}
	asset = strings.ToUpper(strings.TrimSpace(asset))
	if amount.Sign() <= 0 {
		return "", errors.New("transfer amount must be positive")
	}
	privateKeyBytes := make([]byte, 32)
	privateKeyHex = bytes.TrimPrefix(bytes.TrimSpace(privateKeyHex), []byte("0x"))
	if _, err := hex.Decode(privateKeyBytes, privateKeyHex); err != nil || len(privateKeyHex) != 64 {
		clear(privateKeyBytes)
		return "", errors.New("invalid custody private key")
	}
	defer clear(privateKeyBytes)
	hasNonZeroByte := false
	for _, value := range privateKeyBytes {
		hasNonZeroByte = hasNonZeroByte || value != 0
	}
	if !hasNonZeroByte {
		return "", errors.New("invalid custody private key")
	}
	privateKey := secp256k1.PrivKeyFromBytes(privateKeyBytes)
	defer privateKey.Zero()
	if !bytes.Equal(privateKey.Serialize(), privateKeyBytes) {
		return "", errors.New("invalid custody private key")
	}

	var configuredChainID string
	if err := c.call(ctx, "eth_chainId", []any{}, &configuredChainID); err != nil {
		return "", err
	}
	chainID, err := parseHexUint64(configuredChainID)
	if err != nil {
		return "", errors.New("RPC returned an invalid chain ID")
	}
	if chainID != c.chainID {
		return "", ErrWrongChain
	}

	from := addressFromPublicKey(privateKey.PubKey().SerializeUncompressed())
	nonceHex := ""
	if err := c.call(ctx, "eth_getTransactionCount", []any{from, "pending"}, &nonceHex); err != nil {
		return "", err
	}
	nonce, err := parseHexUint64(nonceHex)
	if err != nil {
		return "", errors.New("RPC returned an invalid transaction nonce")
	}
	gasPriceHex := ""
	if err := c.call(ctx, "eth_gasPrice", []any{}, &gasPriceHex); err != nil {
		return "", err
	}
	gasPrice, err := parseHexBigInt(gasPriceHex)
	if err != nil || gasPrice.Sign() <= 0 {
		return "", errors.New("RPC returned an invalid gas price")
	}
	gasPrice.Mul(gasPrice, big.NewInt(12)).Div(gasPrice, big.NewInt(10))

	var txTo []byte
	var txValue *big.Int
	var data []byte
	var gasLimit uint64
	switch asset {
	case "ETH":
		if c.chainID == 137 {
			return "", fmt.Errorf("%w: ETH is not the native asset on Polygon", ErrUnsupportedAsset)
		}
		txTo, txValue, gasLimit = to, decimalToAtomic(amount, 18), nativeTransferGasLimit
	default:
		contract, ok := c.contracts[asset]
		if !ok || strings.TrimSpace(contract) == "" {
			return "", fmt.Errorf("%w: %s", ErrUnsupportedAsset, asset)
		}
		contractBytes, err := decodeAddress(contract)
		if err != nil {
			return "", fmt.Errorf("invalid configured %s token contract", asset)
		}
		decimals := int32(18)
		if asset == "USDT" || asset == "USDC" {
			decimals = 6
		}
		tokenAmount := decimalToAtomic(amount, decimals)
		if tokenAmount == nil || tokenAmount.Sign() <= 0 {
			return "", errors.New("transfer amount is smaller than the token's supported precision")
		}
		txTo, txValue, gasLimit = contractBytes, big.NewInt(0), erc20TransferGasLimit
		data = make([]byte, 4+32+32)
		copy(data[:4], []byte{0xa9, 0x05, 0x9c, 0xbb})
		copy(data[4+12:4+32], to)
		tokenBytes := tokenAmount.Bytes()
		if len(tokenBytes) > 32 {
			return "", errors.New("transfer amount exceeds token limits")
		}
		copy(data[len(data)-len(tokenBytes):], tokenBytes)
	}
	if txValue == nil || txValue.Sign() <= 0 && asset == "ETH" {
		return "", errors.New("transfer amount is smaller than the asset's supported precision")
	}

	raw, err := signLegacyTransaction(nonce, gasPrice, gasLimit, txTo, txValue, data, c.chainID, privateKey)
	if err != nil {
		return "", err
	}
	rawBytes, err := hex.DecodeString(strings.TrimPrefix(raw, "0x"))
	if err != nil {
		return "", errors.New("could not encode signed EVM transaction")
	}
	expectedHash := "0x" + hex.EncodeToString(legacyKeccak256(rawBytes))
	var txHash string
	if err := c.call(ctx, "eth_sendRawTransaction", []any{raw}, &txHash); err != nil {
		if errors.Is(err, ErrRPCRejected) {
			return "", err
		}
		return expectedHash, err
	}
	if !validHash(txHash) {
		return "", errors.New("RPC returned an invalid transaction hash")
	}
	return txHash, nil
}

func (c *Client) call(ctx context.Context, method string, params []any, result any) error {
	requestBody, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return fmt.Errorf("encode chain RPC request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.rpcURL, bytes.NewReader(requestBody))
	if err != nil {
		return errors.New("could not create chain RPC request")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("chain RPC request failed: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return errors.New("could not read chain RPC response")
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("chain RPC returned HTTP %d", response.StatusCode)
	}
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return errors.New("chain RPC returned invalid JSON")
	}
	if envelope.Error != nil {
		if method == "eth_sendRawTransaction" {
			return fmt.Errorf("%w (code %d)", ErrRPCRejected, envelope.Error.Code)
		}
		return fmt.Errorf("chain RPC method %s failed (code %d)", method, envelope.Error.Code)
	}
	if len(envelope.Result) == 0 || bytes.Equal(envelope.Result, []byte("null")) {
		return errors.New("chain RPC returned an empty result")
	}
	if err := json.Unmarshal(envelope.Result, result); err != nil {
		return errors.New("chain RPC returned an invalid result")
	}
	return nil
}

func signLegacyTransaction(
	nonce uint64,
	gasPrice *big.Int,
	gasLimit uint64,
	to []byte,
	value *big.Int,
	data []byte,
	chainID uint64,
	privateKey *secp256k1.PrivateKey,
) (string, error) {
	if gasPrice == nil || gasPrice.Sign() <= 0 || value == nil || value.Sign() < 0 ||
		len(to) != 20 || chainID == 0 {
		return "", errors.New("invalid EVM transaction fields")
	}
	unsigned := rlpList(
		rlpUint64(nonce),
		rlpBytes(gasPrice.Bytes()),
		rlpUint64(gasLimit),
		rlpBytes(to),
		rlpBytes(value.Bytes()),
		rlpBytes(data),
		rlpUint64(chainID),
		rlpBytes(nil),
		rlpBytes(nil),
	)
	hash := legacyKeccak256(unsigned)
	compact := secpECDSA.SignCompact(privateKey, hash, false)
	if len(compact) != 65 || compact[0] < 27 || compact[0] > 30 {
		return "", errors.New("could not sign EVM transaction")
	}
	recoveryID := uint64(compact[0] - 27)
	v := chainID*2 + 35 + (recoveryID & 1)
	signatureR := new(big.Int).SetBytes(compact[1:33])
	signatureS := new(big.Int).SetBytes(compact[33:])
	signed := rlpList(
		rlpUint64(nonce),
		rlpBytes(gasPrice.Bytes()),
		rlpUint64(gasLimit),
		rlpBytes(to),
		rlpBytes(value.Bytes()),
		rlpBytes(data),
		rlpUint64(v),
		rlpBytes(signatureR.Bytes()),
		rlpBytes(signatureS.Bytes()),
	)
	return "0x" + hex.EncodeToString(signed), nil
}

func rlpUint64(value uint64) []byte {
	if value == 0 {
		return rlpBytes(nil)
	}
	var encoded [8]byte
	for i := len(encoded) - 1; value > 0; i-- {
		encoded[i] = byte(value)
		value >>= 8
	}
	first := 0
	for first < len(encoded) && encoded[first] == 0 {
		first++
	}
	return rlpBytes(encoded[first:])
}

func rlpBytes(value []byte) []byte {
	if len(value) == 1 && value[0] < 0x80 {
		return append([]byte(nil), value...)
	}
	if len(value) <= 55 {
		return append([]byte{byte(0x80 + len(value))}, value...)
	}
	length := integerBytes(uint64(len(value)))
	prefix := append([]byte{byte(0xb7 + len(length))}, length...)
	return append(prefix, value...)
}

func rlpList(values ...[]byte) []byte {
	var payload []byte
	for _, value := range values {
		payload = append(payload, value...)
	}
	if len(payload) <= 55 {
		return append([]byte{byte(0xc0 + len(payload))}, payload...)
	}
	length := integerBytes(uint64(len(payload)))
	prefix := append([]byte{byte(0xf7 + len(length))}, length...)
	return append(prefix, payload...)
}

func integerBytes(value uint64) []byte {
	var encoded [8]byte
	for i := len(encoded) - 1; value > 0; i-- {
		encoded[i] = byte(value)
		value >>= 8
	}
	first := 0
	for first < len(encoded) && encoded[first] == 0 {
		first++
	}
	return append([]byte(nil), encoded[first:]...)
}

func decimalToAtomic(value decimal.Decimal, decimals int32) *big.Int {
	atomic := value.Shift(decimals)
	if !atomic.Equal(atomic.Truncate(0)) {
		return nil
	}
	return atomic.BigInt()
}

func decodeAddress(value string) ([]byte, error) {
	trimmed := strings.TrimPrefix(strings.TrimSpace(value), "0x")
	decoded, err := hex.DecodeString(trimmed)
	if err != nil || len(decoded) != 20 {
		return nil, errors.New("invalid EVM address")
	}
	return decoded, nil
}

func ValidateAddress(value string) error {
	_, err := decodeAddress(value)
	return err
}

func addressFromPublicKey(publicKey []byte) string {
	hash := legacyKeccak256(publicKey[1:])
	return "0x" + hex.EncodeToString(hash[len(hash)-20:])
}

func legacyKeccak256(value []byte) []byte {
	hash := sha3.NewLegacyKeccak256()
	_, _ = hash.Write(value)
	return hash.Sum(nil)
}

func parseHexUint64(value string) (uint64, error) {
	integer, err := parseHexBigInt(value)
	if err != nil || !integer.IsUint64() {
		return 0, errors.New("invalid hexadecimal integer")
	}
	return integer.Uint64(), nil
}

func parseHexBigInt(value string) (*big.Int, error) {
	trimmed := strings.TrimPrefix(strings.TrimSpace(value), "0x")
	if trimmed == "" {
		return nil, errors.New("empty hexadecimal integer")
	}
	integer := new(big.Int)
	if _, ok := integer.SetString(trimmed, 16); !ok {
		return nil, errors.New("invalid hexadecimal integer")
	}
	return integer, nil
}

func validHash(value string) bool {
	if len(value) != 66 || !strings.HasPrefix(strings.ToLower(value), "0x") {
		return false
	}
	_, err := hex.DecodeString(value[2:])
	return err == nil
}

func validateRPCURL(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return "", ErrNotConfigured
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && isLoopback(parsed.Hostname())) {
		return "", errors.New("chain RPC URL must use HTTPS")
	}
	return parsed.String(), nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
