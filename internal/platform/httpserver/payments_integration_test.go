package httpserver

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeProvider stands in for the payment provider's API.
type fakeProvider struct {
	orders, refunds atomic.Int64
	failRefund      atomic.Bool
	down            atomic.Bool
	payment         razorpayPayment
}

func (p *fakeProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if key, secret, _ := r.BasicAuth(); key != "rzp_test_key" || secret != "key-secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch {
	case p.down.Load():
		w.WriteHeader(http.StatusBadGateway)
	case strings.HasPrefix(r.URL.Path, "/v1/orders/"):
		items := []razorpayPayment{}
		if p.payment.ID != "" && strings.Contains(r.URL.Path, "/"+p.payment.OrderID+"/") {
			items = append(items, p.payment)
		}
		writeJSON(w, 200, map[string]any{"items": items})
	case r.URL.Path == "/v1/orders":
		var body struct{ Amount int64 }
		_ = json.NewDecoder(r.Body).Decode(&body)
		p.orders.Add(1)
		writeJSON(w, 200, map[string]any{"id": fmt.Sprintf("order_%d", time.Now().UnixNano()), "amount": body.Amount})
	case strings.HasSuffix(r.URL.Path, "/refund"):
		time.Sleep(30 * time.Millisecond)
		if p.failRefund.Load() {
			writeJSON(w, 400, map[string]any{"error": map[string]string{"code": "BAD_REQUEST_ERROR"}})
			return
		}
		writeJSON(w, 200, razorpayRefund{ID: fmt.Sprintf("rfnd_%d_%d", time.Now().UnixNano(), p.refunds.Add(1))})
	default:
		writeJSON(w, 200, p.payment)
	}
}

func sign(secret, message string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}

type paidFlow struct {
	*orderFlow
	provider      *fakeProvider
	providerOrder string
	total         int64
}

func newPaidFlow(t *testing.T) *paidFlow {
	t.Helper()
	provider := &fakeProvider{}
	api := httptest.NewServer(provider)
	t.Cleanup(api.Close)
	f := &paidFlow{orderFlow: newOrderFlow(t, 3, "1"), provider: provider}
	f.server.UsePayments(Razorpay{KeyID: "rzp_test_key", KeySecret: "key-secret", WebhookSecret: "hook-secret", BaseURL: api.URL})
	f.server.templates = loadTemplates("../../../web/templates/*.html")
	t.Cleanup(func() {
		_, _ = f.pool.Exec(context.Background(), `DELETE FROM payment_events WHERE order_id=(SELECT id FROM orders WHERE order_number=$1)`, f.number)
	})
	for range 2 { // Opening the page again must reuse the same provider order.
		if got := serveAsUser(f.server.payPage, f.fixture.userID, http.MethodGet, "/", nil, f.number); got.Code != 200 {
			t.Fatalf("pay page = %d: %s", got.Code, got.Body)
		}
	}
	if n := provider.orders.Load(); n != 1 {
		t.Fatalf("provider orders = %d, want 1", n)
	}
	if err := f.pool.QueryRow(context.Background(), `SELECT provider_order_id,total_minor FROM orders WHERE order_number=$1`, f.number).Scan(&f.providerOrder, &f.total); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *paidFlow) paid(id string) razorpayPayment {
	return razorpayPayment{ID: id + f.number, OrderID: f.providerOrder, Status: "captured", Amount: f.total, Currency: "INR"}
}

func (f *paidFlow) hook(eventID, event string, entity any, want int) {
	f.t.Helper()
	kind := strings.Split(event, ".")[0]
	body, _ := json.Marshal(map[string]any{"event": event, "payload": map[string]any{kind: map[string]any{"entity": entity}}})
	request := httptest.NewRequest(http.MethodPost, "/webhooks/razorpay", strings.NewReader(string(body)))
	request.Header.Set("X-Razorpay-Signature", sign("hook-secret", string(body)))
	request.Header.Set("X-Razorpay-Event-Id", eventID+f.number)
	response := httptest.NewRecorder()
	f.server.paymentWebhook(response, request)
	if response.Code != want {
		f.t.Fatalf("%s = %d: %s", event, response.Code, response.Body)
	}
}

func (f *paidFlow) refund() int {
	return serveAsUser(f.server.adminRefundOnline, f.fixture.userID, http.MethodPost, "/", nil, f.number).Code
}

func TestWebhookPaymentDuplicateLateAndOutOfOrder(t *testing.T) {
	f := newPaidFlow(t)
	failed := f.paid("pay_a")
	failed.Status = "failed"
	f.hook("e1", "payment.failed", failed, 200)
	f.check("placed", "failed", 3, 1)
	short := f.paid("pay_b")
	short.Amount--
	f.hook("e2", "payment.captured", short, 200)
	f.check("placed", "failed", 3, 1)
	for range 3 {
		f.hook("e3", "payment.captured", f.paid("pay_c"), 200)
	}
	f.hook("e4", "payment.captured", f.paid("pay_c"), 200)
	f.hook("e5", "payment.failed", failed, 200) // Late news of the first attempt.
	f.check("placed", "paid", 3, 1)
	f.do("approve-cod", conflict)
	f.do("cancelled", conflict)
	f.do("processing", done)
	f.do("shipped", done)
	if code := f.refund(); code != done {
		t.Fatalf("refund = %d", code)
	}
	f.check("returned", "refunded", 3, 0)
	f.hook("e6", "refund.processed", razorpayRefund{ID: "rfnd_x", PaymentID: "pay_c" + f.number, Amount: f.total}, 200)
	f.hook("e7", "payment.captured", f.paid("pay_c"), 200)
	f.check("returned", "refunded", 3, 0)
}

func TestForgedPaymentsAreRefused(t *testing.T) {
	f := newPaidFlow(t)
	body := `{"event":"payment.captured"}`
	for _, signature := range []string{"", "zz", sign("wrong", body)} {
		request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		request.Header.Set("X-Razorpay-Signature", signature)
		request.Header.Set("X-Razorpay-Event-Id", "x")
		response := httptest.NewRecorder()
		f.server.paymentWebhook(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("signature %q = %d", signature, response.Code)
		}
	}
	form := url.Values{"razorpay_payment_id": {"pay_1"}, "razorpay_order_id": {f.providerOrder}, "razorpay_signature": {sign("wrong", f.providerOrder+"|pay_1")}}
	if got := serveAsUser(f.server.payReturn, f.fixture.userID, http.MethodPost, "/", form, f.number); got.Code != http.StatusBadRequest {
		t.Fatalf("forged return = %d", got.Code)
	}
	// Signed, but the provider says the money was never captured.
	f.provider.payment = razorpayPayment{ID: "pay_1", OrderID: f.providerOrder, Status: "authorized", Amount: f.total, Currency: "INR"}
	form.Set("razorpay_signature", sign("key-secret", f.providerOrder+"|pay_1"))
	serveAsUser(f.server.payReturn, f.fixture.userID, http.MethodPost, "/", form, f.number)
	f.check("placed", "pending", 3, 1)
	f.provider.payment.Status = "captured"
	f.provider.payment.ID += f.number
	serveAsUser(f.server.payReturn, f.fixture.userID, http.MethodPost, "/", form, f.number)
	f.check("placed", "paid", 3, 1)
	// Without a webhook secret nothing may be accepted.
	if validSignature("", []byte(body), sign("", body)) {
		t.Fatal("empty secret accepted")
	}
}

func TestLatePaymentAndSingleRefund(t *testing.T) {
	f := newPaidFlow(t)
	f.do("cancelled", done)
	f.hook("l1", "payment.captured", f.paid("pay_late"), 200)
	f.check("cancelled", "paid", 3, 0)
	f.provider.failRefund.Store(true)
	if code := f.refund(); code != http.StatusBadGateway {
		t.Fatalf("failed refund = %d", code)
	}
	f.check("cancelled", "paid", 3, 0)
	f.provider.failRefund.Store(false)
	var workers sync.WaitGroup
	for range 4 {
		workers.Add(1)
		go func() { defer workers.Done(); f.refund() }()
	}
	workers.Wait()
	if n := f.provider.refunds.Load(); n != 1 {
		t.Fatalf("refunds made = %d, want 1", n)
	}
	f.check("cancelled", "refunded", 3, 0)
}

func TestRefundFromProviderDashboardFreesStock(t *testing.T) {
	f := newPaidFlow(t)
	f.hook("d1", "payment.captured", f.paid("pay_d"), 200)
	f.do("processing", done)
	f.hook("d2", "refund.processed", razorpayRefund{ID: "rfnd_d" + f.number, PaymentID: "pay_d" + f.number, Amount: f.total}, 200)
	f.check("processing", "refunded", 3, 1)
	f.do("shipped", conflict)
	f.do("cancelled", done)
	f.check("cancelled", "refunded", 3, 0)
}

func TestApprovedCODCanStillBePaidOnline(t *testing.T) {
	f := newPaidFlow(t)
	f.do("approve-cod", done)
	f.hook("c1", "payment.captured", f.paid("pay_cod"), 200)
	f.check("placed", "paid", 3, 1)
	f.do("processing", done)
	f.do("shipped", done)
	f.do("record-cash", conflict)
}
