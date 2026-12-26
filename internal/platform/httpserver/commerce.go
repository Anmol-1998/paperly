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
	"github.com/jackc/pgx/v5/pgconn"
)

type CartItem struct {
	SKUID                         int64
	Product, Slug, Variant, Image string
	PrintName                     string
	Wholesale                     Wholesale
	AtWholesale                   bool
	UnitPrice                     int64
	Quantity, Available           int
	LineTotal                     int64
}
type CartView struct {
	Items                     []CartItem
	Subtotal, Shipping, Total int64
	Count                     int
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
	Paying, HasInvoice                           bool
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
	rows, err := s.db.Query(r.Context(), `SELECT s.id,p.name,p.slug,s.display_name,COALESCE('/media/'||p.image_media_id,'/static/images/products/'||p.primary_image_filename),sp.amount_minor,ci.quantity,COALESCE(i.on_hand-i.reserved,0)::int,ci.print_name,COALESCE(sw.amount_minor,0),COALESCE(sw.min_quantity,0) FROM carts c JOIN cart_items ci ON ci.cart_id=c.id JOIN skus s ON s.id=ci.sku_id JOIN products p ON p.id=s.product_id JOIN sku_prices sp ON sp.sku_id=s.id AND sp.valid_until IS NULL LEFT JOIN inventory_stock i ON i.sku_id=s.id LEFT JOIN sku_wholesale sw ON sw.sku_id=s.id WHERE c.user_id=$1 ORDER BY ci.created_at`, userID)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	quantities := map[int64]int{}
	for rows.Next() {
		var x CartItem
		if err := rows.Scan(&x.SKUID, &x.Product, &x.Slug, &x.Variant, &x.Image, &x.UnitPrice, &x.Quantity, &x.Available, &x.PrintName, &x.Wholesale.Price, &x.Wholesale.From); err != nil {
			return v, err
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
	v, err := s.loadCart(r, currentUser(r).ID)
	if err != nil {
		http.Error(w, "Unable to load cart", 500)
		return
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
	http.Redirect(w, r, "/cart", http.StatusSeeOther)
}
func (s *Server) checkoutPage(w http.ResponseWriter, r *http.Request) {
	v, err := s.loadCart(r, currentUser(r).ID)
	if err != nil || len(v.Items) == 0 {
		http.Redirect(w, r, "/cart", http.StatusSeeOther)
		return
	}
	name, phone, address, state := currentUser(r).FullName, "", "", ""
	// Delivery details from the last order save typing. No earlier order is fine.
	_ = s.db.QueryRow(r.Context(), `SELECT shipping_name,shipping_phone,shipping_address,shipping_state FROM orders WHERE user_id=$1 ORDER BY created_at DESC LIMIT 1`, currentUser(r).ID).Scan(&name, &phone, &address, &state)
	data := map[string]any{"Cart": v, "IdempotencyKey": randomHex(16), "Name": name, "Phone": phone, "Address": address, "State": state}
	s.render(w, "checkout.html", pageData{Title: "Checkout — " + s.cfg().Name, User: currentUser(r), Data: data})
}
func (s *Server) checkout(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	name := strings.TrimSpace(r.FormValue("shipping_name"))
	phone := strings.TrimSpace(r.FormValue("shipping_phone"))
	address := strings.TrimSpace(r.FormValue("shipping_address"))
	key := r.FormValue("idempotency_key")
	if len(name) < 2 || len(phone) < 8 || len(phone) > 20 || !phonePattern.MatchString(phone) || len(address) < 12 || len(key) < 16 || len(key) > 128 || strings.ContainsAny(key, " \t\r\n") {
		http.Error(w, "Complete all delivery details", 400)
		return
	}
	state := r.FormValue("shipping_state")
	if _, known := indianStates[state]; !known && (state != "" || s.cfg().SellerGSTIN != "") {
		http.Error(w, "Choose the delivery state", http.StatusBadRequest)
		return
	}
	poNumber := strings.TrimSpace(r.FormValue("po_number"))
	if !u.Business {
		poNumber = ""
	}
	if utf8.RuneCountInString(poNumber) > 40 {
		http.Error(w, "The purchase order number can be up to 40 characters", http.StatusBadRequest)
		return
	}
	tx, err := s.db.BeginTx(r.Context(), pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		http.Error(w, "Checkout unavailable", 500)
		return
	}
	defer tx.Rollback(r.Context())
	var existing string
	err = tx.QueryRow(r.Context(), `SELECT order_number FROM orders WHERE user_id=$1 AND idempotency_key=$2`, u.ID, key).Scan(&existing)
	if err == nil {
		http.Redirect(w, r, "/orders/"+existing, http.StatusSeeOther)
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "Checkout unavailable", http.StatusInternalServerError)
		return
	}
	rows, err := tx.Query(r.Context(), `SELECT s.id,p.name,s.sku_code,s.display_name,sp.amount_minor,ci.quantity,i.on_hand,i.reserved,ci.print_name,COALESCE(sw.amount_minor,0),COALESCE(sw.min_quantity,0) FROM carts c JOIN cart_items ci ON ci.cart_id=c.id JOIN skus s ON s.id=ci.sku_id JOIN products p ON p.id=s.product_id JOIN sku_prices sp ON sp.sku_id=s.id AND sp.valid_until IS NULL JOIN inventory_stock i ON i.sku_id=s.id LEFT JOIN sku_wholesale sw ON sw.sku_id=s.id WHERE c.user_id=$1 AND p.status='published' AND s.status='active' ORDER BY s.id,ci.print_name FOR UPDATE OF i`, u.ID)
	if err != nil {
		http.Error(w, "Checkout unavailable", 500)
		return
	}
	type locked struct {
		id                     int64
		product, code, variant string
		printName              string
		wholesale              Wholesale
		price                  int64
		qty, onHand, reserved  int
	}
	var items []locked
	var subtotal int64
	wanted := map[int64]int{}
	for rows.Next() {
		var x locked
		if err := rows.Scan(&x.id, &x.product, &x.code, &x.variant, &x.price, &x.qty, &x.onHand, &x.reserved, &x.printName, &x.wholesale.Price, &x.wholesale.From); err != nil {
			rows.Close()
			http.Error(w, "Checkout unavailable", 500)
			return
		}
		wanted[x.id] += x.qty
		if wanted[x.id] > x.onHand-x.reserved {
			rows.Close()
			http.Error(w, "An item is no longer available in that quantity", 409)
			return
		}
		items = append(items, x)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		http.Error(w, "Checkout unavailable", http.StatusInternalServerError)
		return
	}
	rows.Close()
	if len(items) == 0 {
		http.Redirect(w, r, "/cart", 303)
		return
	}
	for i := range items {
		x := &items[i]
		x.price = unitPrice(u.Business, x.price, x.wholesale, wanted[x.id])
		subtotal += x.price * int64(x.qty)
	}
	shipping := s.shippingFor(subtotal)
	suffix := randomHex(4)
	if suffix == "" {
		http.Error(w, "Unable to place order", http.StatusInternalServerError)
		return
	}
	number := "PPR-" + time.Now().Format("20060102") + "-" + strings.ToUpper(suffix)
	var orderID int64
	err = tx.QueryRow(r.Context(), `INSERT INTO orders(order_number,user_id,subtotal_minor,shipping_minor,total_minor,shipping_name,shipping_phone,shipping_address,idempotency_key,shipping_state,po_number,company_id,company_name,buyer_gstin) SELECT $1::text,$2::bigint,$3::bigint,$4::bigint,$5::bigint,$6::text,$7::text,$8::text,$9::text,$10::text,$11::text,c.id,COALESCE(c.name,''),COALESCE(c.gstin,'') FROM (SELECT 1) one LEFT JOIN companies c ON c.id=$12::bigint AND c.status='approved' RETURNING id`, number, u.ID, subtotal, shipping, subtotal+shipping, name, phone, address, key, state, poNumber, u.CompanyID).Scan(&orderID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			// A concurrent submission with the same key may have won the unique
			// constraint after the initial lookup. The transaction is aborted by
			// PostgreSQL, so roll it back before reading the committed order.
			_ = tx.Rollback(r.Context())
			var existing string
			if lookupErr := s.db.QueryRow(r.Context(), `SELECT order_number FROM orders WHERE user_id=$1 AND idempotency_key=$2`, u.ID, key).Scan(&existing); lookupErr == nil {
				http.Redirect(w, r, "/orders/"+existing, http.StatusSeeOther)
				return
			}
		}
		http.Error(w, "Unable to place order", 500)
		return
	}
	for _, x := range items {
		if _, err = tx.Exec(r.Context(), `INSERT INTO order_items(order_id,sku_id,sku_code,product_name,variant_name,unit_price_minor,quantity,line_total_minor,print_name) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, orderID, x.id, x.code, x.product, x.variant, x.price, x.qty, x.price*int64(x.qty), x.printName); err != nil {
			http.Error(w, "Unable to place order", http.StatusInternalServerError)
			return
		}
		if _, err = tx.Exec(r.Context(), `UPDATE inventory_stock SET reserved=reserved+$2,version=version+1,updated_at=now() WHERE sku_id=$1`, x.id, x.qty); err != nil {
			http.Error(w, "Unable to place order", http.StatusInternalServerError)
			return
		}
	}
	if _, err = tx.Exec(r.Context(), `DELETE FROM cart_items USING carts WHERE cart_items.cart_id=carts.id AND carts.user_id=$1`, u.ID); err != nil {
		http.Error(w, "Unable to place order", http.StatusInternalServerError)
		return
	}
	if err = s.emailOrder(r.Context(), tx, orderID, "order.placed"); err != nil {
		http.Error(w, "Unable to place order", http.StatusInternalServerError)
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		http.Error(w, "Unable to place order", 500)
		return
	}
	http.Redirect(w, r, "/orders/"+number, http.StatusSeeOther)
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
	err := s.db.QueryRow(r.Context(), `SELECT order_number,status,payment_status,total_minor,created_at,shipping_name,shipping_phone,shipping_address,payment_method,cod_request,courier_tracking,company_name,po_number,EXISTS(SELECT 1 FROM invoices i WHERE i.order_id=orders.id) FROM orders WHERE order_number=$1 AND user_id=$2`, r.PathValue("number"), currentUser(r).ID).Scan(&o.Number, &o.Status, &o.PaymentStatus, &o.Total, &o.CreatedAt, &o.ShippingName, &o.ShippingPhone, &o.ShippingAddress, &o.PaymentMethod, &o.CODRequest, &o.Tracking, &o.Company, &o.PONumber, &o.HasInvoice)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Unable to load order", 500)
		return
	}
	rows, err := s.db.Query(r.Context(), `SELECT sku_id,product_name,variant_name,unit_price_minor,quantity,line_total_minor,print_name FROM order_items WHERE order_id=(SELECT id FROM orders WHERE order_number=$1) ORDER BY id`, o.Number)
	if err != nil {
		http.Error(w, "Unable to load order items", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var x CartItem
		if err := rows.Scan(&x.SKUID, &x.Product, &x.Variant, &x.UnitPrice, &x.Quantity, &x.LineTotal, &x.PrintName); err != nil {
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
