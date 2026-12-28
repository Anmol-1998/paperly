package httpserver

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type AdminStats struct {
	Products, Published, Orders, Customers, LowStock       int
	Asking, ToPack, ToSend, CashDue, RefundDue, Businesses int
	Reviews                                                int
	Received                                               int64
}
type AdminOrder struct {
	Number, CustomerName, CustomerEmail, Status, PaymentStatus string
	Total                                                      int64
	ItemCount                                                  int
	CreatedAt                                                  time.Time
}
type AdminOrderView struct {
	AdminOrder
	ShippingName, ShippingPhone, ShippingAddress string
	PaymentMethod, CODRequest, Tracking          string
	Items                                        []CartItem
	State                                        orderState
	History                                      []OrderEvent
	Company, PONumber, ShippingState             string
	HasInvoice, HasCreditNote                    bool
	Coupon                                       string
	Discount                                     int64
}
type AdminProduct struct {
	ID                                   int64
	Name, Brand, Category, Status, Image string
	SKUCount, Stock                      int
}
type AdminProductView struct {
	AdminProduct
	Description    string
	Personalisable bool
	CustomImage    bool
	GSTRate        *int
	HSN            string
	CategoryID     int64
	BrandID        int64
	Choices        AdminNewProduct
	Notice         string
	SKUs           []SKUView
}
type SelectOption struct {
	ID         int64
	Name, Slug string
}
type AdminNewProduct struct{ Categories, Brands []SelectOption }

var hsnPattern = regexp.MustCompile(`^([0-9]{4,8})?$`)
var skuPattern = regexp.MustCompile(`^[A-Z0-9]+(?:-[A-Z0-9]+)*$`)

func (s *Server) adminDashboard(w http.ResponseWriter, r *http.Request) {
	var x AdminStats
	if err := s.db.QueryRow(r.Context(), `SELECT (SELECT count(*) FROM products),(SELECT count(*) FROM products WHERE status='published'),(SELECT count(*) FROM orders),(SELECT count(*) FROM users WHERE role='customer' AND NOT is_guest),(SELECT count(*) FROM inventory_stock WHERE on_hand-reserved<=5),(SELECT count(*) FROM orders WHERE status='placed' AND cod_request='requested'),(SELECT count(*) FROM orders WHERE status='placed' AND (payment_status='paid' OR (payment_method='cod' AND payment_status<>'refunded'))),(SELECT count(*) FROM orders WHERE status='processing'),(SELECT count(*) FROM orders WHERE payment_method='cod' AND payment_status='pending' AND status IN ('shipped','delivered')),(SELECT count(*) FROM orders WHERE status IN ('cancelled','returned') AND payment_status='paid'),(SELECT count(*) FROM companies WHERE status='waiting'),(SELECT count(*) FROM reviews WHERE status='waiting'),(SELECT COALESCE(sum(total_minor),0) FROM orders WHERE payment_status='paid' AND created_at>now()-interval '30 days')::bigint`).Scan(&x.Products, &x.Published, &x.Orders, &x.Customers, &x.LowStock, &x.Asking, &x.ToPack, &x.ToSend, &x.CashDue, &x.RefundDue, &x.Businesses, &x.Reviews, &x.Received); err != nil {
		s.logger.Error("admin dashboard query", "error", err)
		http.Error(w, "Unable to load dashboard", 500)
		return
	}
	s.render(w, "admin_dashboard.html", pageData{Title: "Admin dashboard — " + s.cfg().Name, User: currentUser(r), Data: x})
}

func (s *Server) adminOrders(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	rows, err := s.db.Query(r.Context(), `SELECT o.order_number,u.full_name,COALESCE(NULLIF(o.contact_email,''),u.email::text),o.status,o.payment_status,o.total_minor,o.created_at,count(oi.id)::int FROM orders o JOIN users u ON u.id=o.user_id LEFT JOIN order_items oi ON oi.order_id=o.id WHERE ($1='' OR o.status=$1 OR ($1='cod' AND o.status='placed' AND o.cod_request='requested') OR ($1='refund-due' AND o.status IN ('cancelled','returned') AND o.payment_status='paid')) AND ($2='' OR strpos(lower(o.order_number||' '||o.shipping_name||' '||u.full_name||' '||COALESCE(NULLIF(o.contact_email,''),u.email::text)||' '||o.shipping_phone),lower($2))>0) GROUP BY o.id,u.full_name,u.email ORDER BY o.created_at DESC LIMIT 100`, status, q)
	if err != nil {
		http.Error(w, "Unable to load orders", 500)
		return
	}
	defer rows.Close()
	var orders []AdminOrder
	for rows.Next() {
		var order AdminOrder
		if err := rows.Scan(&order.Number, &order.CustomerName, &order.CustomerEmail, &order.Status, &order.PaymentStatus, &order.Total, &order.CreatedAt, &order.ItemCount); err != nil {
			http.Error(w, "Unable to load orders", http.StatusInternalServerError)
			return
		}
		orders = append(orders, order)
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "Unable to load orders", 500)
		return
	}
	s.render(w, "admin_orders.html", pageData{Title: "Orders — " + s.cfg().Name + " Admin", User: currentUser(r), Data: map[string]any{"Orders": orders, "Status": status, "Query": q}})
}

func (s *Server) adminOrderDetail(w http.ResponseWriter, r *http.Request) {
	var order AdminOrderView
	err := s.db.QueryRow(r.Context(), `SELECT o.order_number,u.full_name,COALESCE(NULLIF(o.contact_email,''),u.email::text),o.status,o.payment_status,o.total_minor,o.created_at,o.shipping_name,o.shipping_phone,o.shipping_address,o.payment_method,o.cod_request,o.courier_tracking,o.company_name,o.po_number,o.shipping_state,EXISTS(SELECT 1 FROM invoices i WHERE i.order_id=o.id),EXISTS(SELECT 1 FROM credit_notes i WHERE i.order_id=o.id),o.coupon_code,o.discount_minor,count(oi.id)::int FROM orders o JOIN users u ON u.id=o.user_id LEFT JOIN order_items oi ON oi.order_id=o.id WHERE o.order_number=$1 GROUP BY o.id,u.full_name,u.email`, r.PathValue("number")).Scan(&order.Number, &order.CustomerName, &order.CustomerEmail, &order.Status, &order.PaymentStatus, &order.Total, &order.CreatedAt, &order.ShippingName, &order.ShippingPhone, &order.ShippingAddress, &order.PaymentMethod, &order.CODRequest, &order.Tracking, &order.Company, &order.PONumber, &order.ShippingState, &order.HasInvoice, &order.HasCreditNote, &order.Coupon, &order.Discount, &order.ItemCount)
	if err == pgx.ErrNoRows {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Unable to load order", http.StatusInternalServerError)
		return
	}
	rows, err := s.db.Query(r.Context(), `SELECT sku_id,product_name,variant_name,unit_price_minor,quantity,line_total_minor,print_name FROM order_items WHERE order_id=(SELECT id FROM orders WHERE order_number=$1) ORDER BY id`, order.Number)
	if err != nil {
		http.Error(w, "Unable to load order", 500)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var item CartItem
		if err := rows.Scan(&item.SKUID, &item.Product, &item.Variant, &item.UnitPrice, &item.Quantity, &item.LineTotal, &item.PrintName); err != nil {
			http.Error(w, "Unable to load order items", http.StatusInternalServerError)
			return
		}
		order.Items = append(order.Items, item)
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "Unable to load order items", http.StatusInternalServerError)
		return
	}
	order.State = orderState{Status: order.Status, Payment: order.PaymentStatus, PaymentMethod: order.PaymentMethod, CODRequest: order.CODRequest}
	if order.History, err = s.orderHistory(r.Context(), order.Number); err != nil {
		http.Error(w, "Unable to load order history", http.StatusInternalServerError)
		return
	}
	s.render(w, "admin_order.html", pageData{Title: "Order " + order.Number + " — " + s.cfg().Name + " Admin", User: currentUser(r), Data: order})
}

func (s *Server) adminOrderUpdate(w http.ResponseWriter, r *http.Request) {
	requested := strings.TrimSpace(r.FormValue("status"))
	if requested != "placed" && requested != "processing" && requested != "shipped" && requested != "delivered" && requested != "cancelled" {
		http.Error(w, "Invalid order status", http.StatusBadRequest)
		return
	}
	tx, err := s.db.BeginTx(r.Context(), pgx.TxOptions{})
	if err != nil {
		http.Error(w, "Unable to update order", 500)
		return
	}
	defer tx.Rollback(r.Context())
	order, err := lockOrder(r.Context(), tx, r.PathValue("number"), 0)
	orderID, current, payment := order.ID, order.Status, order.Payment
	if err == pgx.ErrNoRows {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Unable to load order", http.StatusInternalServerError)
		return
	}
	if !validOrderTransition(current, requested) {
		http.Error(w, "That order transition is not allowed", http.StatusConflict)
		return
	}
	if current == requested {
		http.Redirect(w, r, "/admin/orders/"+r.PathValue("number"), http.StatusSeeOther)
		return
	}
	if requested == "processing" && !order.CanProcess() {
		http.Error(w, "Only paid orders, or orders approved for cash on delivery, can move to processing", http.StatusConflict)
		return
	}
	if requested == "shipped" && !order.CanShip() {
		http.Error(w, "A refunded order cannot be sent", http.StatusConflict)
		return
	}
	if requested == "cancelled" && payment == "paid" {
		http.Error(w, "Paid orders require a verified refund workflow before cancellation", http.StatusConflict)
		return
	}
	if requested == "cancelled" && current != "cancelled" {
		if err := releaseOrderReservations(r.Context(), tx, orderID); err != nil {
			http.Error(w, "Inventory reservation is inconsistent", 409)
			return
		}
	}
	if requested == "shipped" {
		if err := shipOrderStock(r.Context(), tx, orderID); err != nil {
			http.Error(w, "Inventory reservation is inconsistent", http.StatusConflict)
			return
		}
		// A parcel can be sent before the tax details are filled in. The invoice
		// can then be made later from the order page.
		var problem invoiceProblem
		if err := s.issueInvoice(r.Context(), tx, orderID); err != nil && !errors.As(err, &problem) {
			s.logger.Error("make invoice", "error", err)
			http.Error(w, "Unable to make the invoice", http.StatusInternalServerError)
			return
		}
	}
	tracking := strings.TrimSpace(r.FormValue("courier_tracking"))
	if len(tracking) > 120 {
		http.Error(w, "Courier and tracking details must be 120 characters or fewer", http.StatusBadRequest)
		return
	}
	if _, err = tx.Exec(r.Context(), `UPDATE orders SET status=$2,courier_tracking=CASE WHEN $2='shipped' THEN $3 ELSE courier_tracking END,updated_at=now() WHERE id=$1`, orderID, requested, tracking); err != nil {
		http.Error(w, "Unable to update order", 500)
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit_events(actor_user_id,action,entity_type,entity_id,details) VALUES($1,'order.status_updated','order',$2,jsonb_build_object('from_status',$3::text,'to_status',$4::text))`, currentUser(r).ID, orderID, current, requested); err != nil {
		http.Error(w, "Unable to record order update", 500)
		return
	}
	if err = s.emailOrder(r.Context(), tx, orderID, "order."+requested); err != nil {
		http.Error(w, "Unable to update order", http.StatusInternalServerError)
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		http.Error(w, "Unable to update order", 500)
		return
	}
	http.Redirect(w, r, "/admin/orders/"+r.PathValue("number")+"?saved=1", http.StatusSeeOther)
}

func validOrderTransition(current, requested string) bool {
	if current == requested {
		return true
	}
	switch current {
	case "placed":
		return requested == "processing" || requested == "cancelled"
	case "processing":
		return requested == "shipped" || requested == "cancelled"
	case "shipped":
		return requested == "delivered"
	default:
		return false
	}
}
func (s *Server) adminProducts(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), `SELECT p.id,p.name,b.name,c.name,p.status,COALESCE('/media/'||p.image_media_id,'/static/images/products/'||p.primary_image_filename),count(s.id)::int,COALESCE(sum(i.on_hand-i.reserved),0)::int FROM products p JOIN brands b ON b.id=p.brand_id JOIN categories c ON c.id=p.category_id LEFT JOIN skus s ON s.product_id=p.id LEFT JOIN inventory_stock i ON i.sku_id=s.id WHERE $1='' OR strpos(lower(p.name),lower($1))>0 OR strpos(lower(b.name),lower($1))>0 GROUP BY p.id,b.name,c.name ORDER BY p.updated_at DESC,p.id DESC LIMIT 100`, strings.TrimSpace(r.URL.Query().Get("q")))
	if err != nil {
		http.Error(w, "Unable to load products", 500)
		return
	}
	defer rows.Close()
	var products []AdminProduct
	for rows.Next() {
		var p AdminProduct
		if err := rows.Scan(&p.ID, &p.Name, &p.Brand, &p.Category, &p.Status, &p.Image, &p.SKUCount, &p.Stock); err != nil {
			http.Error(w, "Unable to load products", http.StatusInternalServerError)
			return
		}
		products = append(products, p)
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "Unable to load products", 500)
		return
	}
	s.render(w, "admin_products.html", pageData{Title: "Products — " + s.cfg().Name + " Admin", User: currentUser(r), Data: map[string]any{"Products": products, "Query": r.URL.Query().Get("q"), "Deleted": r.URL.Query().Get("deleted") != ""}})
}
func (s *Server) adminProductNew(w http.ResponseWriter, r *http.Request) {
	choices, err := s.productChoices(r.Context(), 0, 0)
	if err != nil {
		http.Error(w, "Unable to load form", http.StatusInternalServerError)
		return
	}
	s.render(w, "admin_new_product.html", pageData{Title: "Add product — " + s.cfg().Name + " Admin", User: currentUser(r), Data: choices})
}

// productChoices lists the active categories and brands, plus the ones a product
// already uses.
func (s *Server) productChoices(ctx context.Context, categoryID, brandID int64) (AdminNewProduct, error) {
	var out AdminNewProduct
	rows, err := s.db.Query(ctx, `SELECT id,name,slug FROM categories WHERE is_active OR id=$1 ORDER BY name`, categoryID)
	if err != nil {
		return out, err
	}
	if out.Categories, err = pgx.CollectRows(rows, pgx.RowToStructByPos[SelectOption]); err != nil {
		return out, err
	}
	if rows, err = s.db.Query(ctx, `SELECT id,name,slug FROM brands WHERE is_active OR id=$1 ORDER BY name`, brandID); err != nil {
		return out, err
	}
	out.Brands, err = pgx.CollectRows(rows, pgx.RowToStructByPos[SelectOption])
	return out, err
}
func (s *Server) adminProductCreate(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.FormValue("name"))
	slug := slugify(r.FormValue("slug"))
	if slug == "" {
		slug = slugify(name)
	}
	description := strings.TrimSpace(r.FormValue("description"))
	sku := strings.ToUpper(strings.TrimSpace(r.FormValue("sku_code")))
	variant := strings.TrimSpace(r.FormValue("variant_name"))
	categoryID, e1 := parseID(r.FormValue("category_id"))
	brandID, e2 := parseID(r.FormValue("brand_id"))
	price, priceOK := priceField(r, "price")
	stock, ok := intField(r, "stock", 0, 1000000)
	if len(name) < 2 || len(name) > 200 || !slugPattern.MatchString(slug) || len(description) > 3000 || !skuPattern.MatchString(sku) || len(variant) < 1 || e1 != nil || e2 != nil || !priceOK || !ok {
		http.Error(w, "Check the product fields and try again", 400)
		return
	}
	tx, err := s.db.BeginTx(r.Context(), pgx.TxOptions{})
	if err != nil {
		http.Error(w, "Unable to create product", 500)
		return
	}
	defer tx.Rollback(r.Context())
	var productID, skuID int64
	var categorySlug string
	if err = tx.QueryRow(r.Context(), `SELECT slug FROM categories WHERE id=$1 AND is_active`, categoryID).Scan(&categorySlug); err != nil {
		http.Error(w, "Invalid category", 400)
		return
	}
	var brandActive bool
	if err = tx.QueryRow(r.Context(), `SELECT is_active FROM brands WHERE id=$1`, brandID).Scan(&brandActive); err != nil || !brandActive {
		http.Error(w, "Invalid brand", 400)
		return
	}
	err = tx.QueryRow(r.Context(), `INSERT INTO products(category_id,brand_id,name,slug,description,status,primary_image_filename,personalisable) VALUES($1,$2,$3,$4,$5,'draft',$6,$7) RETURNING id`, categoryID, brandID, name, slug, description, categoryImage(categorySlug), r.FormValue("personalisable") != "").Scan(&productID)
	if err != nil {
		http.Error(w, "Product name or slug already exists", 409)
		return
	}
	err = tx.QueryRow(r.Context(), `INSERT INTO skus(product_id,sku_code,display_name,variant_signature) VALUES($1,$2,$3,'default') RETURNING id`, productID, sku, variant).Scan(&skuID)
	if err != nil {
		http.Error(w, "SKU code already exists", 409)
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO sku_prices(sku_id,amount_minor) VALUES($1,$2)`, skuID, price); err != nil {
		http.Error(w, "Unable to save price", 500)
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO inventory_stock(sku_id,on_hand) VALUES($1,$2)`, skuID, stock); err != nil {
		http.Error(w, "Unable to save inventory", 500)
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit_events(actor_user_id,action,entity_type,entity_id) VALUES($1,'product.created','product',$2)`, currentUser(r).ID, productID); err != nil {
		http.Error(w, "Unable to record product creation", http.StatusInternalServerError)
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		http.Error(w, "Unable to create product", 500)
		return
	}
	http.Redirect(w, r, "/admin/products/"+strconv.FormatInt(productID, 10), 303)
}
func (s *Server) adminProductEdit(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var p AdminProductView
	err = s.db.QueryRow(r.Context(), `SELECT p.id,p.name,b.name,c.name,p.status,COALESCE('/media/'||p.image_media_id,'/static/images/products/'||p.primary_image_filename),p.description,p.personalisable,p.image_media_id IS NOT NULL,p.gst_rate_bp,p.hsn_code,p.category_id,p.brand_id FROM products p JOIN brands b ON b.id=p.brand_id JOIN categories c ON c.id=p.category_id WHERE p.id=$1`, id).Scan(&p.ID, &p.Name, &p.Brand, &p.Category, &p.Status, &p.Image, &p.Description, &p.Personalisable, &p.CustomImage, &p.GSTRate, &p.HSN, &p.CategoryID, &p.BrandID)
	if err == pgx.ErrNoRows {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Unable to load product", http.StatusInternalServerError)
		return
	}
	rows, err := s.db.Query(r.Context(), `SELECT s.id,s.sku_code,s.display_name,sp.amount_minor,COALESCE(i.on_hand-i.reserved,0)::int,COALESCE(i.on_hand,0)::int,COALESCE(sw.amount_minor,0),COALESCE(sw.min_quantity,0),s.status<>'active' FROM skus s JOIN sku_prices sp ON sp.sku_id=s.id AND sp.valid_until IS NULL LEFT JOIN inventory_stock i ON i.sku_id=s.id LEFT JOIN sku_wholesale sw ON sw.sku_id=s.id WHERE s.product_id=$1 ORDER BY s.status,s.display_name`, id)
	if err != nil {
		http.Error(w, "Unable to load product variants", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var v SKUView
		if err := rows.Scan(&v.ID, &v.Code, &v.Name, &v.Price, &v.Available, &v.OnHand, &v.Wholesale.Price, &v.Wholesale.From, &v.Hidden); err != nil {
			http.Error(w, "Unable to load product variants", http.StatusInternalServerError)
			return
		}
		p.SKUs = append(p.SKUs, v)
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "Unable to load product variants", http.StatusInternalServerError)
		return
	}
	if p.Choices, err = s.productChoices(r.Context(), p.CategoryID, p.BrandID); err != nil {
		http.Error(w, "Unable to load product", http.StatusInternalServerError)
		return
	}
	query := r.URL.Query()
	switch {
	case query.Get("archived") != "":
		p.Notice = "This product has been ordered before, so it was archived instead of deleted. Customers can no longer see it."
	case query.Get("hidden") != "":
		p.Notice = "That option has been ordered before, so it was hidden instead of deleted."
	case query.Get("saved") != "":
		p.Notice = "Saved."
	}
	s.render(w, "admin_product.html", pageData{Title: p.Name + " — " + s.cfg().Name + " Admin", User: currentUser(r), Data: p})
}
func (s *Server) adminProductUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r.PathValue("id"))
	status := r.FormValue("status")
	description := strings.TrimSpace(r.FormValue("description"))
	name := strings.TrimSpace(r.FormValue("name"))
	if err != nil || len(name) < 2 || len(name) > 200 || len(description) > 3000 || (status != "draft" && status != "published" && status != "archived") {
		http.Error(w, "Invalid product update", 400)
		return
	}
	categoryID, categoryErr := parseID(r.FormValue("category_id"))
	brandID, brandErr := parseID(r.FormValue("brand_id"))
	if categoryErr != nil || brandErr != nil {
		http.Error(w, "Choose a category and a brand", http.StatusBadRequest)
		return
	}
	var gstRate *int
	hsn := strings.TrimSpace(r.FormValue("hsn_code"))
	if text := strings.TrimSpace(r.FormValue("gst_rate")); text != "" {
		rate, err := parseRupees(text) // The same two-decimal format works for a percentage.
		if err != nil || rate > 5000 {
			http.Error(w, "The GST rate must be a percentage such as 5 or 18", http.StatusBadRequest)
			return
		}
		value := int(rate)
		gstRate = &value
	}
	if !hsnPattern.MatchString(hsn) {
		http.Error(w, "The HSN code must be 4 to 8 digits", http.StatusBadRequest)
		return
	}
	tx, err := s.db.BeginTx(r.Context(), pgx.TxOptions{})
	if err != nil {
		http.Error(w, "Unable to update product", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback(r.Context())
	if status == "published" {
		var ready bool
		if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM products p JOIN skus s ON s.product_id=p.id AND s.status='active' JOIN sku_prices sp ON sp.sku_id=s.id AND sp.valid_until IS NULL JOIN inventory_stock i ON i.sku_id=s.id WHERE p.id=$1)`, id).Scan(&ready); err != nil {
			http.Error(w, "Unable to validate product", 500)
			return
		}
		if !ready {
			http.Error(w, "A published product needs an active SKU, price, and inventory row", http.StatusConflict)
			return
		}
	}
	tag, err := tx.Exec(r.Context(), `UPDATE products SET name=$4,personalisable=$5,gst_rate_bp=$6,hsn_code=$7,category_id=$8,brand_id=$9,description=$2,status=$3,published_at=CASE WHEN $3='published' THEN COALESCE(published_at,now()) ELSE NULL END,updated_at=now() WHERE id=$1`, id, description, status, name, r.FormValue("personalisable") != "", gstRate, hsn, categoryID, brandID)
	if err != nil || tag.RowsAffected() != 1 {
		http.Error(w, "Unable to update product", 500)
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit_events(actor_user_id,action,entity_type,entity_id,details) VALUES($1,'product.updated','product',$2,jsonb_build_object('status',$3::text))`, currentUser(r).ID, id, status); err != nil {
		http.Error(w, "Unable to record product update", http.StatusInternalServerError)
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		http.Error(w, "Unable to update product", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/products/"+r.PathValue("id")+"?saved=1", 303)
}
func (s *Server) adminInventoryUpdate(w http.ResponseWriter, r *http.Request) {
	skuID, err := parseID(r.PathValue("skuID"))
	onHand, ok := intField(r, "on_hand", 0, 1000000)
	price, priceOK := priceField(r, "price")
	if err != nil || !ok || !priceOK {
		http.Error(w, "Invalid stock or price", 400)
		return
	}
	var wholesale Wholesale
	if strings.TrimSpace(r.FormValue("wholesale_price")) != "" {
		var priceOK, fromOK bool
		wholesale.Price, priceOK = priceField(r, "wholesale_price")
		wholesale.From, fromOK = intField(r, "wholesale_from", 2, maxBusinessQuantity)
		if !priceOK || !fromOK || wholesale.Price >= price {
			http.Error(w, "The wholesale price must be below the normal price, from a quantity of 2 or more", http.StatusBadRequest)
			return
		}
	}
	tx, err := s.db.BeginTx(r.Context(), pgx.TxOptions{})
	if err != nil {
		http.Error(w, "Unable to update stock", 500)
		return
	}
	defer tx.Rollback(r.Context())
	tag, err := tx.Exec(r.Context(), `UPDATE inventory_stock SET on_hand=$2,version=version+1,updated_at=now() WHERE sku_id=$1 AND reserved<=$2`, skuID, onHand)
	if err != nil || tag.RowsAffected() != 1 {
		http.Error(w, "Stock cannot be below reserved quantity", 409)
		return
	}
	var currentPrice int64
	if err = tx.QueryRow(r.Context(), `SELECT amount_minor FROM sku_prices WHERE sku_id=$1 AND valid_until IS NULL`, skuID).Scan(&currentPrice); err != nil {
		http.Error(w, "Unable to load current price", 500)
		return
	}
	if currentPrice != price {
		if _, err = tx.Exec(r.Context(), `UPDATE sku_prices SET valid_until=now() WHERE sku_id=$1 AND valid_until IS NULL`, skuID); err != nil {
			http.Error(w, "Unable to close current price", 500)
			return
		}
		if _, err = tx.Exec(r.Context(), `INSERT INTO sku_prices(sku_id,amount_minor) VALUES($1,$2)`, skuID, price); err != nil {
			http.Error(w, "Unable to save price", 500)
			return
		}
	}
	if err = saveWholesale(r.Context(), tx, skuID, wholesale); err != nil {
		http.Error(w, "Unable to save wholesale price", http.StatusInternalServerError)
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit_events(actor_user_id,action,entity_type,entity_id,details) VALUES($1,'inventory.updated','sku',$2,jsonb_build_object('on_hand',$3::int,'price_minor',$4::bigint))`, currentUser(r).ID, skuID, onHand, price); err != nil {
		http.Error(w, "Unable to record inventory update", 500)
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		http.Error(w, "Unable to update inventory", 500)
		return
	}
	http.Redirect(w, r, withQueryValue(r.FormValue("next"), "saved", "1"), http.StatusSeeOther)
}
