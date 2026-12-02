package chain

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	secp256k1 "github.com/decred/dcrd/dcrec/secp256k1/v4"
	"github.com/nyle/nylepay/internal/config"
	"github.com/shopspring/decimal"
)

func TestRLPEncodings(t *testing.T) {
	if got, want := hex.EncodeToString(rlpBytes([]byte("cat"))), "83636174"; got != want {
		t.Fatalf("rlpBytes(cat) = %s, want %s", got, want)
	}
	encoded := rlpList(rlpBytes([]byte("cat")), rlpBytes([]byte("dog")))
	if got, want := hex.EncodeToString(encoded), "c88363617483646f67"; got != want {
		t.Fatalf("rlpList(cat,dog) = %s, want %s", got, want)
	}
}

func TestAddressFromCustodyPrivateKey(t *testing.T) {
	keyBytes := make([]byte, 32)
	keyBytes[31] = 1
	key := secp256k1.PrivKeyFromBytes(keyBytes)
	defer key.Zero()
	if got, want := addressFromPublicKey(key.PubKey().SerializeUncompressed()),
		"0x7e5f4552091a69125d5dfcb7b8c2659029395bdf"; got != want {
		t.Fatalf("derived address = %s, want %s", got, want)
	}
}

func TestConfirmationsUsesTransactionAndLatestBlocks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode JSON-RPC request: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch request.Method {
		case "eth_chainId":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"0x1"}`))
		case "eth_getTransactionByHash":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"hash":"0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","blockNumber":"0xa"}}`))
		case "eth_blockNumber":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"0xc"}`))
		default:
			t.Errorf("unexpected RPC method %q", request.Method)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":null}`))
		}
	}))
	defer server.Close()

	client, err := NewClient("ETHEREUM", config.CryptoConfig{EthereumRPCURL: server.URL}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	confirmations, err := client.Confirmations(context.Background(),
		"0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	if confirmations != 3 {
		t.Fatalf("confirmations = %d, want 3", confirmations)
	}
}

func TestSendTransferSignsAndBroadcastsOnlyThroughConfiguredRPC(t *testing.T) {
	const expectedHash = "0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	var rawTransaction string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode JSON-RPC request: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch request.Method {
		case "eth_chainId":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"0x1"}`))
		case "eth_getTransactionCount":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"0x1"}`))
		case "eth_gasPrice":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"0x3b9aca00"}`))
		case "eth_sendRawTransaction":
			if len(request.Params) != 1 || json.Unmarshal(request.Params[0], &rawTransaction) != nil {
				t.Error("sendRawTransaction did not include a raw transaction")
			}
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"` + expectedHash + `"}`))
		default:
			t.Errorf("unexpected RPC method %q", request.Method)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":null}`))
		}
	}))
	defer server.Close()

	client, err := NewClient("ETHEREUM", config.CryptoConfig{EthereumRPCURL: server.URL}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	privateKey := strings.Repeat("0", 63) + "1"
	got, err := client.SendTransfer(context.Background(), []byte(privateKey),
		"0x1111111111111111111111111111111111111111", "ETH", decimal.RequireFromString("0.1"))
	if err != nil {
		t.Fatal(err)
	}
	if got != expectedHash {
		t.Fatalf("tx hash = %s, want %s", got, expectedHash)
	}
	if !strings.HasPrefix(rawTransaction, "0x") || len(rawTransaction) < 100 {
		t.Fatalf("signed transaction is missing or too short: %q", rawTransaction)
	}
}

func TestSendTransferRejectsWrongChainBeforeBuildingTransaction(t *testing.T) {
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode JSON-RPC request: %v", err)
			return
		}
		methods = append(methods, request.Method)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"0x89"}`))
	}))
	defer server.Close()
	client, err := NewClient("ETHEREUM", config.CryptoConfig{EthereumRPCURL: server.URL}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	privateKey := strings.Repeat("0", 63) + "1"
	_, err = client.SendTransfer(context.Background(), []byte(privateKey),
		"0x1111111111111111111111111111111111111111", "ETH", decimal.RequireFromString("0.1"))
	if !errors.Is(err, ErrWrongChain) {
		t.Fatalf("SendTransfer error = %v, want wrong-chain error", err)
	}
	if len(methods) != 1 || methods[0] != "eth_chainId" {
		t.Fatalf("RPC methods after wrong-chain response = %v", methods)
	}
}

func TestSendTransferRejectsZeroPrivateKey(t *testing.T) {
	client, err := NewClient("ETHEREUM", config.CryptoConfig{EthereumRPCURL: "https://rpc.example"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.SendTransfer(context.Background(), []byte(strings.Repeat("0", 64)),
		"0x1111111111111111111111111111111111111111", "ETH", decimal.RequireFromString("0.1"))
	if err == nil || !strings.Contains(err.Error(), "private key") {
		t.Fatalf("SendTransfer with zero private key error = %v", err)
	}
}

func TestNewClientRequiresConfiguredSecureRPC(t *testing.T) {
	if _, err := NewClient("ETHEREUM", config.CryptoConfig{}, nil); err == nil {
		t.Fatal("NewClient accepted an empty RPC URL")
	}
	if _, err := NewClient("ETHEREUM", config.CryptoConfig{EthereumRPCURL: "http://example.com"}, nil); err == nil {
		t.Fatal("NewClient accepted a non-local HTTP RPC URL")
	}
}
