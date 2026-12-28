package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// testGSTIN returns a number with the right format and check character.
func testGSTIN(state, serial string) string {
	first := state + "ABCDE" + serial + "F1Z"
	return first + string(gstinCheck(first))
}

func TestGSTIN(t *testing.T) {
	// The example number printed in public GST guides.
	if !validGSTIN("27AAPFU0939F1ZV") {
		t.Error("rejected a valid GSTIN")
	}
	for _, bad := range []string{"", "27AAPFU0939F1ZW", "27AAPFU0993F1ZV", "99AAPFU0939F1ZV", "27aapfu0939f1zv", "27AAPFU0939F1Z"} {
		if validGSTIN(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestInvoiceTaxAddsUp(t *testing.T) {
	seller := InvoiceParty{StateCode: "27"}
	lines := []InvoiceLine{{Name: "a", HSN: "4820", Quantity: 1, RateBP: 1800, Amount: 11800}, {Name: "b", HSN: "4820", Quantity: 3, RateBP: 500, Amount: 9999}, {Name: "c", HSN: "9609", Quantity: 1, RateBP: 0, Amount: 500}}
	home := buildInvoice(seller, InvoiceParty{StateCode: "27"}, lines, 7900, 0)
	if first := home.Lines[0]; first.Taxable != 10000 || first.CGST != 900 || first.SGST != 900 || first.IGST != 0 {
		t.Errorf("18%% of 100 = %+v", first)
	}
	if delivery := home.Lines[3]; delivery.RateBP != 1800 || delivery.HSN != "4820" {
		t.Errorf("delivery = %+v", delivery)
	}
	away := buildInvoice(seller, InvoiceParty{StateCode: "29"}, lines, 0, 0)
	if away.Lines[0].IGST != 1800 || away.Total.CGST != 0 {
		t.Errorf("another state = %+v", away.Lines[0])
	}
	for _, doc := range []Invoice{home, away} {
		for _, l := range append(doc.Lines, doc.Total) {
			if l.Taxable+l.CGST+l.SGST+l.IGST != l.Amount || l.CGST != l.SGST {
				t.Errorf("does not add up: %+v", l)
			}
		}
	}
	for amount := int64(1); amount < 3000; amount++ {
		l := taxLine(InvoiceLine{RateBP: 1200, Amount: amount}, true)
		if l.Taxable+l.CGST+l.SGST != amount || l.CGST != l.SGST {
			t.Fatalf("%d: %+v", amount, l)
		}
	}
}

func TestFinancialYear(t *testing.T) {
	for at, want := range map[string]string{"2027-03-31T18:29:59Z": "26-27", "2027-03-31T18:30:00Z": "27-28", "2026-12-26T00:00:00Z": "26-27", "2099-12-01T00:00:00Z": "99-00"} {
		parsed, _ := time.Parse(time.RFC3339, at)
		if got := financialYear(parsed); got != want {
			t.Errorf("financialYear(%s) = %s, want %s", at, got, want)
		}
	}
}

func TestWholesalePriceNeedsApprovalAndQuantity(t *testing.T) {
	server, pool, fixture := newCommerceIntegrationFixture(t, 500)
	ctx := context.Background()
	gstin := testGSTIN("27", time.Now().Format("0405"))
	var companyID int64
	if err := pool.QueryRow(ctx, `INSERT INTO companies(name,gstin,phone) VALUES('Sunrise School',$1,'+91 98765 43210') RETURNING id`, gstin).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM companies WHERE id=$1`, companyID) })
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM orders WHERE user_id=$1`, fixture.userID)
		_, _ = pool.Exec(context.Background(), `UPDATE users SET company_id=NULL WHERE id=$1`, fixture.userID)
	})
	if _, err := pool.Exec(ctx, `INSERT INTO sku_wholesale(sku_id,amount_minor,min_quantity) VALUES($1,8000,10)`, fixture.skuID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE products SET personalisable=true WHERE id=(SELECT product_id FROM skus WHERE id=$1)`, fixture.skuID); err != nil {
		t.Fatal(err)
	}
	as := func(user User, handler http.HandlerFunc, form url.Values) *httptest.ResponseRecorder {
		user.ID = fixture.userID
		request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request = request.WithContext(context.WithValue(request.Context(), userKey, &user))
		response := httptest.NewRecorder()
		handler(response, request)
		return response
	}
	customer, business := User{CompanyID: &companyID}, User{CompanyID: &companyID, Business: true}
	buy := func(user User, key string, quantities ...string) (subtotal int64, company string) {
		t.Helper()
		for i, q := range quantities {
			if got := as(user, server.addCartItem, url.Values{"sku_id": {itoa(fixture.skuID)}, "quantity": {q}, "print_name": {strings.Repeat("a", i)}}); got.Code != done {
				t.Fatalf("add %s = %d: %s", q, got.Code, got.Body)
			}
		}
		if got := as(user, server.checkout, url.Values{"shipping_name": {"Test Customer"}, "shipping_phone": {"+91 98765 43210"}, "shipping_address": {"42 Integration Test Road"}, "shipping_state": {"27"}, "po_number": {"PO-9"}, "idempotency_key": {"wholesale-" + key}}); got.Code != done {
			t.Fatalf("checkout = %d: %s", got.Code, got.Body)
		}
		var po string
		if err := pool.QueryRow(ctx, `SELECT subtotal_minor,company_name,po_number FROM orders WHERE user_id=$1 ORDER BY id DESC LIMIT 1`, fixture.userID).Scan(&subtotal, &company, &po); err != nil {
			t.Fatal(err)
		}
		if (po == "PO-9") != user.Business {
			t.Fatalf("po = %q", po)
		}
		return
	}
	if got, company := buy(customer, "unapproved", "10"); got != 100000 || company != "" {
		t.Errorf("unapproved: %d %q", got, company)
	}
	if _, err := pool.Exec(ctx, `UPDATE companies SET status='approved' WHERE id=$1`, companyID); err != nil {
		t.Fatal(err)
	}
	if got, _ := buy(business, "below-min", "9"); got != 90000 {
		t.Errorf("9 items = %d", got)
	}
	if got, company := buy(business, "two-names", "6", "4"); got != 80000 || company != "Sunrise School" {
		t.Errorf("6+4 items = %d %q", got, company)
	}
	if got, _ := buy(business, "large-order", "150"); got != 1200000 {
		t.Errorf("150 items = %d", got)
	}
	if got := as(customer, server.addCartItem, url.Values{"sku_id": {itoa(fixture.skuID)}, "quantity": {"150"}}); got.Code != conflict {
		t.Errorf("customer bought 150: %d", got.Code)
	}
}

func TestInvoicesAreNumberedOnceWithoutGaps(t *testing.T) {
	ctx := context.Background()
	flows := []*orderFlow{newOrderFlow(t, 3, "1"), newOrderFlow(t, 3, "1"), newOrderFlow(t, 3, "1")}
	pool := flows[0].pool
	// The database may already hold invoices, so count on from the last one.
	var last int
	if err := pool.QueryRow(ctx, `SELECT COALESCE((SELECT last_number FROM invoice_counters WHERE financial_year=$1),0)`, financialYear(time.Now())).Scan(&last); err != nil {
		t.Fatal(err)
	}
	for _, f := range flows {
		t.Cleanup(func() {
			_, _ = f.pool.Exec(context.Background(), `DELETE FROM invoices WHERE order_id=(SELECT id FROM orders WHERE order_number=$1)`, f.number)
		})
		f.server.site.SellerGSTIN = "27AAPFU0939F1ZV"
		if _, err := pool.Exec(ctx, `UPDATE orders SET shipping_state='29' WHERE order_number=$1`, f.number); err != nil {
			t.Fatal(err)
		}
		f.do("approve-cod", done)
		f.do("processing", done)
	}
	flows[2].do("shipped", done) // No GST rate yet: the parcel is sent, without an invoice.
	var made int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM invoices i JOIN orders o ON o.id=i.order_id WHERE o.order_number=$1`, flows[2].number).Scan(&made); err != nil || made != 0 {
		t.Fatalf("made=%d err=%v", made, err)
	}
	for _, f := range flows {
		if _, err := pool.Exec(ctx, `UPDATE products SET gst_rate_bp=1800,hsn_code='4820' WHERE id=(SELECT product_id FROM skus WHERE id=$1)`, f.fixture.skuID); err != nil {
			t.Fatal(err)
		}
	}
	create := func(f *orderFlow) int {
		return serveAsUser(f.server.adminInvoiceCreate, f.fixture.userID, http.MethodPost, "/", nil, f.number).Code
	}
	if code := create(flows[0]); code != conflict {
		t.Fatalf("invoice before sending = %d", code)
	}
	var workers sync.WaitGroup
	for _, f := range flows[:2] {
		workers.Add(1)
		go func() { defer workers.Done(); f.do("shipped", done) }()
	}
	workers.Wait()
	for range 2 {
		if code := create(flows[2]); code != done {
			t.Fatalf("make invoice = %d", code)
		}
	}
	numbers := map[string]bool{}
	for _, f := range flows {
		var number string
		var raw []byte
		if err := pool.QueryRow(ctx, `SELECT i.number,i.document FROM invoices i JOIN orders o ON o.id=i.order_id WHERE o.order_number=$1`, f.number).Scan(&number, &raw); err != nil {
			t.Fatal(err)
		}
		var doc Invoice
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if doc.Total.IGST == 0 || doc.Total.Amount != 17900 || doc.Buyer.State != "Karnataka" || len(number) > 16 {
			t.Errorf("invoice = %+v", doc)
		}
		numbers[number[len(number)-5:]] = true
	}
	for next := last + 1; next <= last+3; next++ {
		if !numbers[fmt.Sprintf("%05d", next)] {
			t.Fatalf("numbers after %d = %v", last, numbers)
		}
	}
	other := serveAsUser(flows[0].server.invoicePage, flows[1].fixture.userID, http.MethodGet, "/", nil, flows[0].number)
	if other.Code != http.StatusNotFound {
		t.Fatalf("another customer saw an invoice: %d", other.Code)
	}
}
