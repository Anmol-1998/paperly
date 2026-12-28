package httpserver

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

type CartItem struct {
	SKUID                         int64
	Product, Slug, Variant, Image string
	PrintName                     string
	Wholesale                     Wholesale
	AtWholesale                   bool
	Gone                          bool // No longer sold.
	UnitPrice                     int64
	Quantity, Available           int
	LineTotal                     int64
}
type CartView struct {
	Gone                      bool
	Items                     []CartItem
	Subtotal, Shipping, Total int64
	Count                     int
	Coupon, CouponProblem     string
	Discount                  int64
}
type OrderSummary struct {
	Number, Status, PaymentStatus string
	Total                         int64
	CreatedAt                     time.Time
}
type OrderView struct {
	OrderSummary
	ShippingName, ShippingPhone, ShippingAddress string
	PaymentMethod, CODRequest, Tracking          string
	Items                                        []CartItem
	State                                        orderState
	Paying, HasInvoice, HasCreditNote            bool
	Coupon                                       string
	Discount                                     int64
	Company, PONumber                            string
}

var phonePattern = regexp.MustCompile(`^[+0-9][0-9 ()-]{7,19}$`)

func (s *Server) shippingFor(subtotal int64) int64 {
	if subtotal == 0 || subtotal >= s.cfg().FreeShippingMinor {
		return 0
	}
	return s.cfg().ShippingFlatMinor
}

func (s *Server) loadCart(r *http.Request, userID int64) (CartView, error) {
	var v CartView
	rows, err := s.db.Query(r.Context(), `SELECT s.id,p.name,p.slug,s.display_name,COALESCE('/media/'||p.image_media_id,'/static/images/products/'||p.primary_image_filename),sp.amount_minor,ci.quantity,COALESCE(i.on_hand-i.reserved,0)::int,ci.print_name,COALESCE(sw.amount_minor,0),COALESCE(sw.min_quantity,0),NOT(p.status='published' AND s.status='active') FROM carts c JOIN cart_items ci ON ci.cart_id=c.id JOIN skus s ON s.id=ci.sku_id JOIN products p ON p.id=s.product_id JOIN sku_prices sp ON sp.sku_id=s.id AND sp.valid_until IS NULL LEFT JOIN inventory_stock i ON i.sku_id=s.id LEFT JOIN sku_wholesale sw ON sw.sku_id=s.id WHERE c.user_id=$1 ORDER BY ci.created_at`, userID)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	quantities := map[int64]int{}
	for rows.Next() {
		var x CartItem
		if err := rows.Scan(&x.SKUID, &x.Product, &x.Slug, &x.Variant, &x.Image, &x.UnitPrice, &x.Quantity, &x.Available, &x.PrintName, &x.Wholesale.Price, &x.Wholesale.From, &x.Gone); err != nil {
			return v, err
		}
		if x.Gone {
			v.Gone = true
		}
		quantities[x.SKUID] += x.Quantity
		v.Count += x.Quantity
		v.Items = append(v.Items, x)
	}
	for i := range v.Items {
		x := &v.Items[i]
		price := unitPrice(currentUser(r).Business, x.UnitPrice, x.Wholesale, quantities[x.SKUID])
		x.AtWholesale, x.UnitPrice = price != x.UnitPrice, price
		x.LineTotal = x.UnitPrice * int64(x.Quantity)
		v.Subtotal += x.LineTotal
	}
	v.Shipping = s.shippingFor(v.Subtotal)
	v.Total = v.Subtotal + v.Shipping
	return v, rows.Err()
}
func (s *Server) cartPage(w http.ResponseWriter, r *http.Request) {
	var v CartView
	if u := currentUser(r); u != nil {
		var err error
		if v, err = s.loadCart(r, u.ID); err == nil {
			err = s.addCoupon(r.Context(), &v, u)
		}
		if err != nil {
			s.logger.Error("load cart", "error", err)
			http.Error(w, "Unable to load cart", 500)
			return
		}
	}
	if r.URL.Query().Get("coupon") != "" {
		v.Coupon, v.CouponProblem = "", "This coupon code is not valid."
	}
	s.render(w, "cart.html", pageData{Title: "Your cart — " + s.cfg().Name, User: currentUser(r), Data: v})
}
func (s *Server) addCartItem(w http.ResponseWriter, r *http.Request) {
	skuID, err := parseID(r.FormValue("sku_id"))
	qty, ok := intField(r, "quantity", 1, maxBusinessQuantity)
	if err != nil || !ok {
		http.Error(w, "Invalid item", 400)
		return
	}
	s.changeCart(w, r, skuID, qty, true)
}
func (s *Server) updateCartItem(w http.ResponseWriter, r *http.Request) {
	skuID, err := parseID(r.PathValue("skuID"))
	qty, ok := intField(r, "quantity", 0, maxBusinessQuantity)
	if err != nil || !ok {
		http.Error(w, "Invalid quantity", 400)
		return
	}
	s.changeCart(w, r, skuID, qty, false)
}

// changeCart sets a cart line, or adds to it. The same item with a different
// printed name is a separate line, and all lines share the available stock.
func (s *Server) changeCart(w http.ResponseWriter, r *http.Request, skuID int64, qty int, add bool) {
	ctx, userID := r.Context(), currentUser(r).ID
	printName := strings.Join(strings.Fields(r.FormValue("print_name")), " ")
	if utf8.RuneCountInString(printName) > 12 || strings.ContainsFunc(printName, unicode.IsControl) {
		http.Error(w, "The printed name can be up to 12 letters", http.StatusBadRequest)
		return
	}
	fail := func(err error) {
		s.logger.Error("change cart", "error", err)
		http.Error(w, "Unable to update cart", http.StatusInternalServerError)
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		fail(err)
		return
	}
	defer tx.Rollback(ctx)
	// The upsert locks the cart, so two quick taps are counted one after the other.
	var cartID int64
	if err := tx.QueryRow(ctx, `INSERT INTO carts(user_id) VALUES($1) ON CONFLICT(user_id) DO UPDATE SET updated_at=now() RETURNING id`, userID).Scan(&cartID); err != nil {
		fail(err)
		return
	}
	if qty == 0 {
		if _, err := tx.Exec(ctx, `DELETE FROM cart_items WHERE cart_id=$1 AND sku_id=$2 AND print_name=$3`, cartID, skuID, printName); err != nil {
			fail(err)
			return
		}
	} else {
		var available, line, others int
		var personalisable bool
		err := tx.QueryRow(ctx, `SELECT COALESCE(i.on_hand-i.reserved,0)::int,p.personalisable,COALESCE((SELECT quantity FROM cart_items WHERE cart_id=$2 AND sku_id=$1 AND print_name=$3),0)::int,COALESCE((SELECT sum(quantity) FROM cart_items WHERE cart_id=$2 AND sku_id=$1 AND print_name<>$3),0)::int FROM skus s JOIN products p ON p.id=s.product_id LEFT JOIN inventory_stock i ON i.sku_id=s.id WHERE s.id=$1 AND s.status='active' AND p.status='published'`, skuID, cartID, printName).Scan(&available, &personalisable, &line, &others)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			fail(err)
			return
		}
		if printName != "" && !personalisable {
			http.Error(w, "A name cannot be printed on this item", http.StatusBadRequest)
			return
		}
		if !add {
			line = 0
		}
		if err != nil || line+qty > currentUser(r).MaxQuantity() || line+qty+others > available {
			http.Error(w, "This quantity is not available", http.StatusConflict)
			return
		}
		if _, err := tx.Exec(ctx, `INSERT INTO cart_items(cart_id,sku_id,print_name,quantity) VALUES($1,$2,$3,$4) ON CONFLICT(cart_id,sku_id,print_name) DO UPDATE SET quantity=EXCLUDED.quantity,updated_at=now()`, cartID, skuID, printName, line+qty); err != nil {
			fail(err)
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		fail(err)
		return
	}
	next := "/cart"
	if r.FormValue("next") != "" {
		next = safeNext(r.FormValue("next"))
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}
func (s *Server) checkoutPage(w http.ResponseWriter, r *http.Request) {
	v, err := s.loadCart(r, currentUser(r).ID)
	if err != nil || len(v.Items) == 0 || v.Gone {
		http.Redirect(w, r, "/cart", http.StatusSeeOther)
		return
	}
	if err := s.addCoupon(r.Context(), &v, currentUser(r)); err != nil {
		s.logger.Error("load coupon", "error", err)
		http.Error(w, "Unable to load checkout", http.StatusInternalServerError)
		return
	}
	name, phone, address, state, email := currentUser(r).FullName, "", "", "", ""
	if currentUser(r).Guest {
		name = ""
	}
	// Delivery details from the last order save typing. No earlier order is fine.
	_ = s.db.QueryRow(r.Context(), `SELECT shipping_name,shipping_phone,shipping_address,shipping_state,contact_email FROM orders WHERE user_id=$1 ORDER BY created_at DESC LIMIT 1`, currentUser(r).ID).Scan(&name, &phone, &address, &state, &email)
	data := map[string]any{"Cart": v, "IdempotencyKey": randomHex(16), "Name": name, "Phone": phone, "Address": address, "State": state, "Email": email, "Changed": r.URL.Query().Get("changed")}
	s.render(w, "checkout.html", pageData{Title: "Checkout — " + s.cfg().Name, User: currentUser(r), Data: data})
}
func (s *Server) checkout(w http.ResponseWriter, r *http.Request) {
	u, ctx := currentUser(r), r.Context()
	name, phone, address, state, problem := s.deliveryDetails(r)
	key := r.FormValue("idempotency_key")
	if problem == "" && (len(key) < 16 || len(key) > 128 || strings.ContainsAny(key, " \t\r\n")) {
		problem = "Open the checkout page again"
	}
	if problem != "" {
		http.Error(w, problem, http.StatusBadRequest)
		return
	}
	var email, guestKey string
	if u.Guest {
		email, guestKey = strings.ToLower(strings.TrimSpace(r.FormValue("email"))), randomHex(16)
		if !validEmail(email) || guestKey == "" {
			http.Error(w, "Enter a valid email address", http.StatusBadRequest)
			return
		}
	}
	poNumber := strings.TrimSpace(r.FormValue("po_number"))
	if !u.Business {
		poNumber = ""
	}
	if utf8.RuneCountInString(poNumber) > 40 {
		http.Error(w, "The purchase order number can be up to 40 characters", http.StatusBadRequest)
		return
	}
	existing := func() bool {
		var number string
		if err := s.db.QueryRow(ctx, `SELECT order_number FROM orders WHERE user_id=$1 AND idempotency_key=$2`, u.ID, key).Scan(&number); err != nil {
			return false
		}
		http.Redirect(w, r, "/orders/"+number, http.StatusSeeOther)
		return true
	}
	if existing() {
		return
	}
	var number string
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var orderID int64
		var err error
		orderID, number, err = s.placeOrder(ctx, tx, orderRequest{CartUserID: u.ID, CustomerID: u.ID, CompanyID: u.CompanyID, Business: u.Business, Name: name, Phone: phone, Address: address, State: state, Key: key, PONumber: poNumber, ExpectedTotal: r.FormValue("expected_total"), Coupon: true, ContactEmail: email, GuestKey: guestKey})
		if err != nil {
			return err
		}
		if u.Guest {
			if _, err := tx.Exec(ctx, `UPDATE users SET full_name=$2,updated_at=now() WHERE id=$1`, u.ID, name); err != nil {
				return err
			}
		}
		return s.emailOrder(ctx, tx, orderID, "order.placed")
	})
	switch {
	case err == nil:
		http.Redirect(w, r, "/orders/"+number, http.StatusSeeOther)
	case (isDuplicate(err) || isCartProblem(err)) && existing():
		// A second tap with the same key: the first one made the order and emptied
		// the cart. The unique constraint is what guarantees a single order.
	case errors.Is(err, errCouponGone):
		// It ran out, or this customer used it before. Show the price without it.
		if _, err := s.db.Exec(ctx, `UPDATE carts SET coupon_code='' WHERE user_id=$1`, u.ID); err != nil {
			s.logger.Error("remove coupon", "error", err)
		}
		http.Redirect(w, r, "/checkout?changed=coupon", http.StatusSeeOther)
	case errors.Is(err, errCartChanged):
		http.Redirect(w, r, "/checkout?changed=1", http.StatusSeeOther)
	case errors.Is(err, errCartEmpty):
		http.Redirect(w, r, "/cart", http.StatusSeeOther)
	case isCartProblem(err):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		s.logger.Error("place order", "error", err)
		http.Error(w, "Unable to place order", http.StatusInternalServerError)
	}
}
func (s *Server) ordersPage(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), `SELECT order_number,status,payment_status,total_minor,created_at FROM orders WHERE user_id=$1 ORDER BY created_at DESC`, currentUser(r).ID)
	if err != nil {
		http.Error(w, "Unable to load orders", 500)
		return
	}
	defer rows.Close()
	var orders []OrderSummary
	for rows.Next() {
		var o OrderSummary
		if err := rows.Scan(&o.Number, &o.Status, &o.PaymentStatus, &o.Total, &o.CreatedAt); err != nil {
			http.Error(w, "Unable to load orders", http.StatusInternalServerError)
			return
		}
		orders = append(orders, o)
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "Unable to load orders", http.StatusInternalServerError)
		return
	}
	s.render(w, "orders.html", pageData{Title: "Your orders — " + s.cfg().Name, User: currentUser(r), Data: orders})
}
func (s *Server) orderDetail(w http.ResponseWriter, r *http.Request) {
	var o OrderView
	err := s.db.QueryRow(r.Context(), `SELECT order_number,status,payment_status,total_minor,created_at,shipping_name,shipping_phone,shipping_address,payment_method,cod_request,courier_tracking,company_name,po_number,EXISTS(SELECT 1 FROM invoices i WHERE i.order_id=orders.id),EXISTS(SELECT 1 FROM credit_notes i WHERE i.order_id=orders.id),coupon_code,discount_minor FROM orders WHERE order_number=$1 AND user_id=$2`, r.PathValue("number"), currentUser(r).ID).Scan(&o.Number, &o.Status, &o.PaymentStatus, &o.Total, &o.CreatedAt, &o.ShippingName, &o.ShippingPhone, &o.ShippingAddress, &o.PaymentMethod, &o.CODRequest, &o.Tracking, &o.Company, &o.PONumber, &o.HasInvoice, &o.HasCreditNote, &o.Coupon, &o.Discount)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Unable to load order", 500)
		return
	}
	rows, err := s.db.Query(r.Context(), `SELECT oi.sku_id,oi.product_name,oi.variant_name,oi.unit_price_minor,oi.quantity,oi.line_total_minor,oi.print_name,CASE WHEN p.status='published' THEN p.slug ELSE '' END FROM order_items oi JOIN skus k ON k.id=oi.sku_id JOIN products p ON p.id=k.product_id WHERE oi.order_id=(SELECT id FROM orders WHERE order_number=$1) ORDER BY oi.id`, o.Number)
	if err != nil {
		http.Error(w, "Unable to load order items", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var x CartItem
		if err := rows.Scan(&x.SKUID, &x.Product, &x.Variant, &x.UnitPrice, &x.Quantity, &x.LineTotal, &x.PrintName, &x.Slug); err != nil {
			http.Error(w, "Unable to load order items", http.StatusInternalServerError)
			return
		}
		o.Items = append(o.Items, x)
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "Unable to load order items", http.StatusInternalServerError)
		return
	}
	o.State = orderState{Status: o.Status, Payment: o.PaymentStatus, PaymentMethod: o.PaymentMethod, CODRequest: o.CODRequest}
	o.Paying = r.URL.Query().Get("paying") != "" && o.State.unpaid()
	s.render(w, "order.html", pageData{Title: fmt.Sprintf("Order %s — %s", o.Number, s.cfg().Name), User: currentUser(r), Data: o})
}

func (s *Server) cancelOrder(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	tx, err := s.db.BeginTx(r.Context(), pgx.TxOptions{})
	if err != nil {
		http.Error(w, "Unable to cancel order", 500)
		return
	}
	defer tx.Rollback(r.Context())
	var orderID int64
	var status, payment string
	err = tx.QueryRow(r.Context(), `SELECT id,status,payment_status FROM orders WHERE order_number=$1 AND user_id=$2 FOR UPDATE`, r.PathValue("number"), u.ID).Scan(&orderID, &status, &payment)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Unable to load order", 500)
		return
	}
	if status != "placed" {
		http.Error(w, "Only placed orders can be cancelled from your account", http.StatusConflict)
		return
	}
	if payment == "paid" {
		http.Error(w, "Paid orders require support-assisted refund processing", http.StatusConflict)
		return
	}
	if err := releaseOrderReservations(r.Context(), tx, orderID); err != nil {
		http.Error(w, "Unable to release inventory", http.StatusConflict)
		return
	}
	if _, err = tx.Exec(r.Context(), `UPDATE orders SET status='cancelled',updated_at=now() WHERE id=$1`, orderID); err != nil {
		http.Error(w, "Unable to cancel order", 500)
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit_events(actor_user_id,action,entity_type,entity_id,details) VALUES($1,'order.cancelled_by_customer','order',$2,'{}'::jsonb)`, u.ID, orderID); err != nil {
		http.Error(w, "Unable to record cancellation", 500)
		return
	}
	if err = s.emailOrder(r.Context(), tx, orderID, "order.cancelled_by_customer"); err != nil {
		http.Error(w, "Unable to cancel order", http.StatusInternalServerError)
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		http.Error(w, "Unable to cancel order", 500)
		return
	}
	http.Redirect(w, r, "/orders/"+r.PathValue("number")+"?cancelled=1", http.StatusSeeOther)
}
