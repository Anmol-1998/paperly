package httpserver

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Razorpay holds the credentials for online payments. The secrets are only ever
// read from the environment and are never sent to the browser.
type Razorpay struct {
	KeyID, KeySecret, WebhookSecret string
	// BaseURL is changed only by tests.
	BaseURL string
}

func (p Razorpay) enabled() bool { return p.KeyID != "" }

// TestMode reports whether the key belongs to Razorpay's test mode.
func (p Razorpay) TestMode() bool { return strings.HasPrefix(p.KeyID, "rzp_test_") }

type razorpayPayment struct {
	ID       string `json:"id"`
	OrderID  string `json:"order_id"`
	Status   string `json:"status"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type razorpayRefund struct {
	ID        string `json:"id"`
	PaymentID string `json:"payment_id"`
	Amount    int64  `json:"amount"`
	Status    string `json:"status"`
}

// providerError is an answer from the provider that says the request failed.
type providerError struct {
	Status int
	Text   string
}

func (e providerError) Error() string { return e.Text }

var paymentHTTP = &http.Client{Timeout: 12 * time.Second}

func (p Razorpay) call(ctx context.Context, method, path string, body, result any) error {
	base := p.BaseURL
	if base == "" {
		base = "https://api.razorpay.com"
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, base+path, reader)
	if err != nil {
		return err
	}
	request.SetBasicAuth(p.KeyID, p.KeySecret)
	request.Header.Set("Content-Type", "application/json")
	response, err := paymentHTTP.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		var problem struct {
			Error struct {
				Code, Description string
			}
		}
		_ = json.Unmarshal(raw, &problem)
		return providerError{response.StatusCode, fmt.Sprintf("razorpay %s %s: %d %s %s", method, path, response.StatusCode, problem.Error.Code, problem.Error.Description)}
	}
	return json.Unmarshal(raw, result)
}

func (p Razorpay) createOrder(ctx context.Context, receipt string, amount int64) (string, error) {
	var created struct {
		ID     string `json:"id"`
		Amount int64  `json:"amount"`
	}
	err := p.call(ctx, http.MethodPost, "/v1/orders", map[string]any{"amount": amount, "currency": "INR", "receipt": receipt}, &created)
	if err == nil && (created.ID == "" || created.Amount != amount) {
		err = fmt.Errorf("razorpay returned an unexpected order for %s", receipt)
	}
	return created.ID, err
}

func (p Razorpay) payment(ctx context.Context, id string) (razorpayPayment, error) {
	var found razorpayPayment
	err := p.call(ctx, http.MethodGet, "/v1/payments/"+url.PathEscape(id), nil, &found)
	return found, err
}

// orderPayments returns every payment attempt made for one provider order.
func (p Razorpay) orderPayments(ctx context.Context, providerOrder string) ([]razorpayPayment, error) {
	var found struct {
		Items []razorpayPayment `json:"items"`
	}
	err := p.call(ctx, http.MethodGet, "/v1/orders/"+url.PathEscape(providerOrder)+"/payments", nil, &found)
	return found.Items, err
}

func (p Razorpay) refund(ctx context.Context, paymentID, receipt string, amount int64) (razorpayRefund, error) {
	var made razorpayRefund
	err := p.call(ctx, http.MethodPost, "/v1/payments/"+url.PathEscape(paymentID)+"/refund", map[string]any{"amount": amount, "receipt": receipt}, &made)
	if err == nil && made.ID == "" {
		err = fmt.Errorf("razorpay returned no refund for %s", receipt)
	}
	return made, err
}

func validSignature(secret string, message []byte, signature string) bool {
	given, err := hex.DecodeString(signature)
	if err != nil || secret == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(message)
	return hmac.Equal(mac.Sum(nil), given)
}
