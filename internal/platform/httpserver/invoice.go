package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// indianStates maps GST state codes to names.
var indianStates = map[string]string{
	"01": "Jammu and Kashmir", "02": "Himachal Pradesh", "03": "Punjab", "04": "Chandigarh", "05": "Uttarakhand",
	"06": "Haryana", "07": "Delhi", "08": "Rajasthan", "09": "Uttar Pradesh", "10": "Bihar", "11": "Sikkim",
	"12": "Arunachal Pradesh", "13": "Nagaland", "14": "Manipur", "15": "Mizoram", "16": "Tripura", "17": "Meghalaya",
	"18": "Assam", "19": "West Bengal", "20": "Jharkhand", "21": "Odisha", "22": "Chhattisgarh", "23": "Madhya Pradesh",
	"24": "Gujarat", "26": "Dadra and Nagar Haveli and Daman and Diu", "27": "Maharashtra", "29": "Karnataka", "30": "Goa",
	"31": "Lakshadweep", "32": "Kerala", "33": "Tamil Nadu", "34": "Puducherry", "35": "Andaman and Nicobar Islands",
	"36": "Telangana", "37": "Andhra Pradesh", "38": "Ladakh",
}

type stateOption struct{ Code, Name string }

func stateOptions() []stateOption {
	var out []stateOption
	for code, name := range indianStates {
		out = append(out, stateOption{code, name})
	}
	slices.SortFunc(out, func(a, b stateOption) int { return strings.Compare(a.Name, b.Name) })
	return out
}

type InvoiceParty struct{ Name, Company, Address, GSTIN, State, StateCode string }

type InvoiceLine struct {
	Name, HSN                         string
	Quantity                          int
	RateBP                            int
	Taxable, CGST, SGST, IGST, Amount int64
}

func (l InvoiceLine) Rate() string { return percent(l.RateBP) }

type Invoice struct {
	Number, OrderNumber, PONumber string
	Issued                        time.Time
	Seller, Buyer                 InvoiceParty
	Lines                         []InvoiceLine
	Total                         InvoiceLine
	SameState                     bool
}

func percent(bp int) string { return rupees(int64(bp)) + "%" }

// taxLine splits a price that already includes GST into its taxable value and
// tax. Within one state the tax is two equal halves; between states it is one.
func taxLine(l InvoiceLine, sameState bool) InvoiceLine {
	base := int64(10000 + l.RateBP)
	l.Taxable = (l.Amount*10000 + base/2) / base
	tax := l.Amount - l.Taxable
	if !sameState {
		l.IGST = tax
		return l
	}
	if tax%2 != 0 { // Keep both halves equal to the paisa.
		tax--
		l.Taxable++
	}
	l.CGST, l.SGST = tax/2, tax/2
	return l
}

func buildInvoice(seller, buyer InvoiceParty, lines []InvoiceLine, shipping int64) Invoice {
	doc := Invoice{Seller: seller, Buyer: buyer, SameState: seller.StateCode == buyer.StateCode}
	if shipping > 0 {
		// Delivery follows the goods it carries. With mixed rates the highest is used.
		highest := InvoiceLine{}
		for _, l := range lines {
			if l.RateBP >= highest.RateBP {
				highest = l
			}
		}
		lines = append(lines, InvoiceLine{Name: "Delivery", HSN: highest.HSN, Quantity: 1, RateBP: highest.RateBP, Amount: shipping})
	}
	for _, l := range lines {
		l = taxLine(l, doc.SameState)
		doc.Lines = append(doc.Lines, l)
		doc.Total.Taxable += l.Taxable
		doc.Total.CGST += l.CGST
		doc.Total.SGST += l.SGST
		doc.Total.IGST += l.IGST
		doc.Total.Amount += l.Amount
	}
	return doc
}

// financialYear returns the Indian financial year, which starts on 1 April.
func financialYear(at time.Time) string {
	at = at.In(india)
	start := at.Year()
	if at.Month() < time.April {
		start--
	}
	return fmt.Sprintf("%02d-%02d", start%100, (start+1)%100)
}

var india = time.FixedZone("IST", 5*3600+1800)

// invoiceProblem explains why an order has no tax invoice yet.
type invoiceProblem string

func (p invoiceProblem) Error() string { return string(p) }

// issueInvoice makes the tax invoice for an order, once. Numbers have no gaps
// because the counter changes in the same transaction as the invoice.
func (s *Server) issueInvoice(ctx context.Context, tx pgx.Tx, orderID int64) error {
	c := s.cfg()
	if c.SellerGSTIN == "" {
		return invoiceProblem("Add your GSTIN under Shop look to make tax invoices.")
	}
	var exists bool
	var orderNumber, po, stateCode string
	var shipping, total int64
	var buyer InvoiceParty
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM invoices WHERE order_id=o.id),order_number,po_number,shipping_state,shipping_minor,total_minor,shipping_name,company_name,shipping_address,buyer_gstin FROM orders o WHERE id=$1 FOR UPDATE`, orderID).Scan(&exists, &orderNumber, &po, &stateCode, &shipping, &total, &buyer.Name, &buyer.Company, &buyer.Address, &buyer.GSTIN); err != nil {
		return err
	}
	if exists {
		return nil
	}
	buyer.StateCode, buyer.State = stateCode, indianStates[stateCode]
	if buyer.State == "" {
		return invoiceProblem("This order has no delivery state, so its tax cannot be worked out.")
	}
	rows, err := tx.Query(ctx, `SELECT oi.product_name||' ('||oi.variant_name||')',oi.quantity,oi.line_total_minor,p.gst_rate_bp,p.hsn_code FROM order_items oi JOIN skus s ON s.id=oi.sku_id JOIN products p ON p.id=s.product_id WHERE oi.order_id=$1 ORDER BY oi.id`, orderID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var lines []InvoiceLine
	for rows.Next() {
		var l InvoiceLine
		var rate *int
		if err := rows.Scan(&l.Name, &l.Quantity, &l.Amount, &rate, &l.HSN); err != nil {
			return err
		}
		if rate == nil || l.HSN == "" {
			return invoiceProblem("Set the GST rate and HSN code of " + l.Name + " to make the tax invoice.")
		}
		l.RateBP = *rate
		lines = append(lines, l)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	seller := InvoiceParty{Name: c.BusinessName, Address: c.BusinessAddress, GSTIN: c.SellerGSTIN, StateCode: c.SellerGSTIN[:2], State: indianStates[c.SellerGSTIN[:2]]}
	doc := buildInvoice(seller, buyer, lines, shipping)
	if doc.Total.Amount != total {
		return fmt.Errorf("invoice total %d does not match order total %d", doc.Total.Amount, total)
	}
	doc.Issued, doc.OrderNumber, doc.PONumber = time.Now().In(india), orderNumber, po
	year := financialYear(doc.Issued)
	var sequence int
	if err := tx.QueryRow(ctx, `INSERT INTO invoice_counters(financial_year,last_number) VALUES($1,1) ON CONFLICT(financial_year) DO UPDATE SET last_number=invoice_counters.last_number+1 RETURNING last_number`, year).Scan(&sequence); err != nil {
		return err
	}
	doc.Number = fmt.Sprintf("INV/%s/%05d", year, sequence)
	encoded, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO invoices(order_id,number,document,issued_at) VALUES($1,$2,$3,$4)`, orderID, doc.Number, encoded, doc.Issued)
	return err
}

func (s *Server) adminInvoiceCreate(w http.ResponseWriter, r *http.Request) {
	ctx, number := r.Context(), r.PathValue("number")
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		order, err := lockOrder(ctx, tx, number, 0)
		if err != nil {
			return err
		}
		if order.Status != "shipped" && order.Status != "delivered" {
			return invoiceProblem("The tax invoice is made when the parcel is sent.")
		}
		return s.issueInvoice(ctx, tx, order.ID)
	})
	var problem invoiceProblem
	switch {
	case errors.As(err, &problem):
		http.Error(w, problem.Error(), http.StatusConflict)
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case err != nil:
		s.logger.Error("make invoice", "order", number, "error", err)
		http.Error(w, "Unable to make the invoice", http.StatusInternalServerError)
	default:
		http.Redirect(w, r, "/orders/"+number+"/invoice", http.StatusSeeOther)
	}
}

// invoicePage shows an invoice to the customer who placed the order and to
// administrators.
func (s *Server) invoicePage(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	var raw []byte
	err := s.db.QueryRow(r.Context(), `SELECT i.document FROM invoices i JOIN orders o ON o.id=i.order_id WHERE o.order_number=$1 AND (o.user_id=$2 OR $3)`, r.PathValue("number"), user.ID, user.Role == "admin").Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	var doc Invoice
	if err == nil {
		err = json.Unmarshal(raw, &doc)
	}
	if err != nil {
		http.Error(w, "Unable to load invoice", http.StatusInternalServerError)
		return
	}
	s.render(w, "invoice.html", pageData{Title: "Invoice " + doc.Number, User: user, Data: doc})
}
