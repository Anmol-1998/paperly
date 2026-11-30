package httpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type CartItem struct {
	SKUID                         int64
	Product, Slug, Variant, Image string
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
	Items                                        []CartItem
}

var phonePattern = regexp.MustCompile(`^[+0-9][0-9 ()-]{7,19}$`)

func (s *Server) shippingFor(subtotal int64) int64 {
	if subtotal == 0 || subtotal >= s.site.FreeShippingMinor {
		return 0
	}
	return s.site.ShippingFlatMinor
}

func (s *Server) loadCart(r *http.Request, userID int64) (CartView, error) {
	var v CartView
	rows, err := s.db.Query(r.Context(), `SELECT s.id,p.name,p.slug,s.display_name,p.primary_image_filename,sp.amount_minor,ci.quantity,COALESCE(i.on_hand-i.reserved,0)::int FROM carts c JOIN cart_items ci ON ci.cart_id=c.id JOIN skus s ON s.id=ci.sku_id JOIN products p ON p.id=s.product_id JOIN sku_prices sp ON sp.sku_id=s.id AND sp.valid_until IS NULL LEFT JOIN inventory_stock i ON i.sku_id=s.id WHERE c.user_id=$1 ORDER BY ci.created_at`, userID)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var x CartItem
		if err := rows.Scan(&x.SKUID, &x.Product, &x.Slug, &x.Variant, &x.Image, &x.UnitPrice, &x.Quantity, &x.Available); err != nil {
			return v, err
		}
		x.LineTotal = x.UnitPrice * int64(x.Quantity)
		v.Subtotal += x.LineTotal
		v.Count += x.Quantity
		v.Items = append(v.Items, x)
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
	s.render(w, "cart.html", pageData{Title: "Your cart — " + s.site.Name, User: currentUser(r), Data: v})
}
func (s *Server) addCartItem(w http.ResponseWriter, r *http.Request) {
	skuID, err := parseID(r.FormValue("sku_id"))
	qty, ok := intField(r, "quantity", 1, 99)
	if err != nil || !ok {
		http.Error(w, "Invalid item", 400)
		return
	}
	var available int
	err = s.db.QueryRow(r.Context(), `SELECT COALESCE(i.on_hand-i.reserved,0)::int FROM skus s JOIN products p ON p.id=s.product_id LEFT JOIN inventory_stock i ON i.sku_id=s.id WHERE s.id=$1 AND s.status='active' AND p.status='published'`, skuID).Scan(&available)
	if err != nil || available < qty {
		http.Error(w, "This quantity is not available", 409)
		return
	}
	uid := currentUser(r).ID
	var resultingQuantity int
	err = s.db.QueryRow(r.Context(), `WITH cart AS (
		INSERT INTO carts(user_id) VALUES($1)
		ON CONFLICT(user_id) DO UPDATE SET updated_at=now()
		RETURNING id
	)
	INSERT INTO cart_items(cart_id,sku_id,quantity)
	SELECT id,$2,$3 FROM cart
	ON CONFLICT(cart_id,sku_id) DO UPDATE
	SET quantity=cart_items.quantity+EXCLUDED.quantity,updated_at=now()
	WHERE cart_items.quantity+EXCLUDED.quantity<=LEAST(99,$4)
	RETURNING quantity`, uid, skuID, qty, available).Scan(&resultingQuantity)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "This quantity is not available", http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, "Unable to add item", 500)
		return
	}
	http.Redirect(w, r, "/cart", http.StatusSeeOther)
}
func (s *Server) updateCartItem(w http.ResponseWriter, r *http.Request) {
	skuID, err := parseID(r.PathValue("skuID"))
	qty, ok := intField(r, "quantity", 0, 99)
	if err != nil || !ok {
		http.Error(w, "Invalid quantity", 400)
		return
	}
	uid := currentUser(r).ID
	if qty == 0 {
		_, err = s.db.Exec(r.Context(), `DELETE FROM cart_items ci USING carts c WHERE ci.cart_id=c.id AND c.user_id=$1 AND ci.sku_id=$2`, uid, skuID)
	} else {
		var available int
		if s.db.QueryRow(r.Context(), `SELECT COALESCE(on_hand-reserved,0) FROM inventory_stock WHERE sku_id=$1`, skuID).Scan(&available) != nil || available < qty {
			http.Error(w, "This quantity is not available", 409)
			return
		}
		_, err = s.db.Exec(r.Context(), `UPDATE cart_items ci SET quantity=$3,updated_at=now() FROM carts c WHERE ci.cart_id=c.id AND c.user_id=$1 AND ci.sku_id=$2`, uid, skuID, qty)
	}
	if err != nil {
		http.Error(w, "Unable to update cart", 500)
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
	data := map[string]any{"Cart": v, "IdempotencyKey": randomHex(16)}
	s.render(w, "checkout.html", pageData{Title: "Checkout — " + s.site.Name, User: currentUser(r), Data: data})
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
	rows, err := tx.Query(r.Context(), `SELECT s.id,p.name,s.sku_code,s.display_name,sp.amount_minor,ci.quantity,i.on_hand,i.reserved FROM carts c JOIN cart_items ci ON ci.cart_id=c.id JOIN skus s ON s.id=ci.sku_id JOIN products p ON p.id=s.product_id JOIN sku_prices sp ON sp.sku_id=s.id AND sp.valid_until IS NULL JOIN inventory_stock i ON i.sku_id=s.id WHERE c.user_id=$1 AND p.status='published' AND s.status='active' ORDER BY s.id FOR UPDATE OF i`, u.ID)
	if err != nil {
		http.Error(w, "Checkout unavailable", 500)
		return
	}
	type locked struct {
		id                     int64
		product, code, variant string
		price                  int64
		qty, onHand, reserved  int
	}
	var items []locked
	var subtotal int64
	for rows.Next() {
		var x locked
		if err := rows.Scan(&x.id, &x.product, &x.code, &x.variant, &x.price, &x.qty, &x.onHand, &x.reserved); err != nil {
			rows.Close()
			http.Error(w, "Checkout unavailable", 500)
			return
		}
		if x.qty > x.onHand-x.reserved {
			rows.Close()
			http.Error(w, "An item is no longer available in that quantity", 409)
			return
		}
		subtotal += x.price * int64(x.qty)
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
	shipping := s.shippingFor(subtotal)
	suffix := randomHex(4)
	if suffix == "" {
		http.Error(w, "Unable to place order", http.StatusInternalServerError)
		return
	}
	number := "PPR-" + time.Now().Format("20060102") + "-" + strings.ToUpper(suffix)
	var orderID int64
	err = tx.QueryRow(r.Context(), `INSERT INTO orders(order_number,user_id,subtotal_minor,shipping_minor,total_minor,shipping_name,shipping_phone,shipping_address,idempotency_key) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, number, u.ID, subtotal, shipping, subtotal+shipping, name, phone, address, key).Scan(&orderID)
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
		if _, err = tx.Exec(r.Context(), `INSERT INTO order_items(order_id,sku_id,sku_code,product_name,variant_name,unit_price_minor,quantity,line_total_minor) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, orderID, x.id, x.code, x.product, x.variant, x.price, x.qty, x.price*int64(x.qty)); err != nil {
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
	s.render(w, "orders.html", pageData{Title: "Your orders — " + s.site.Name, User: currentUser(r), Data: orders})
}
func (s *Server) orderDetail(w http.ResponseWriter, r *http.Request) {
	var o OrderView
	err := s.db.QueryRow(r.Context(), `SELECT order_number,status,payment_status,total_minor,created_at,shipping_name,shipping_phone,shipping_address FROM orders WHERE order_number=$1 AND user_id=$2`, r.PathValue("number"), currentUser(r).ID).Scan(&o.Number, &o.Status, &o.PaymentStatus, &o.Total, &o.CreatedAt, &o.ShippingName, &o.ShippingPhone, &o.ShippingAddress)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Unable to load order", 500)
		return
	}
	rows, err := s.db.Query(r.Context(), `SELECT sku_id,product_name,variant_name,unit_price_minor,quantity,line_total_minor FROM order_items WHERE order_id=(SELECT id FROM orders WHERE order_number=$1) ORDER BY id`, o.Number)
	if err != nil {
		http.Error(w, "Unable to load order items", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var x CartItem
		if err := rows.Scan(&x.SKUID, &x.Product, &x.Variant, &x.UnitPrice, &x.Quantity, &x.LineTotal); err != nil {
			http.Error(w, "Unable to load order items", http.StatusInternalServerError)
			return
		}
		o.Items = append(o.Items, x)
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "Unable to load order items", http.StatusInternalServerError)
		return
	}
	s.render(w, "order.html", pageData{Title: fmt.Sprintf("Order %s — %s", o.Number, s.site.Name), User: currentUser(r), Data: o})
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
	if err = tx.Commit(r.Context()); err != nil {
		http.Error(w, "Unable to cancel order", 500)
		return
	}
	http.Redirect(w, r, "/orders/"+r.PathValue("number")+"?cancelled=1", http.StatusSeeOther)
}

func releaseOrderReservations(ctx context.Context, tx pgx.Tx, orderID int64) error {
	rows, err := tx.Query(ctx, `SELECT sku_id,quantity FROM order_items WHERE order_id=$1 ORDER BY sku_id FOR UPDATE`, orderID)
	if err != nil {
		return err
	}
	type reservation struct {
		skuID    int64
		quantity int
	}
	var reservations []reservation
	for rows.Next() {
		var item reservation
		if err := rows.Scan(&item.skuID, &item.quantity); err != nil {
			rows.Close()
			return err
		}
		reservations = append(reservations, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range reservations {
		tag, err := tx.Exec(ctx, `UPDATE inventory_stock SET reserved=reserved-$2,version=version+1,updated_at=now() WHERE sku_id=$1 AND reserved >= $2`, item.skuID, item.quantity)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("inventory reservation is inconsistent")
		}
	}
	return nil
}
