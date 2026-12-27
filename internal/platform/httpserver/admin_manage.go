package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
)

// stillUsed reports a foreign key error: an order was placed for the item at the
// same moment as the delete.
func stillUsed(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// adminProductDelete removes a product that was never ordered. One with orders is
// archived instead, because old orders, returns and invoices still need it.
func (s *Server) adminProductDelete(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	fail := func(err error) {
		s.logger.Error("delete product", "error", err)
		http.Error(w, "Unable to delete product", http.StatusInternalServerError)
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var name string
		var mediaID *int64
		if err := tx.QueryRow(ctx, `SELECT name,image_media_id FROM products WHERE id=$1 FOR UPDATE`, id).Scan(&name, &mediaID); err != nil {
			return err
		}
		// Stock rows are locked first, as at checkout. Otherwise an order placed at
		// the same moment and this delete could each wait for the other.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM inventory_stock WHERE sku_id IN (SELECT id FROM skus WHERE product_id=$1) ORDER BY sku_id FOR UPDATE`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM products WHERE id=$1`, id); err != nil {
			return err
		}
		if mediaID != nil {
			if _, err := tx.Exec(ctx, `DELETE FROM media WHERE id=$1`, *mediaID); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,entity_type,entity_id,details) VALUES($1,'product.deleted','product',$2,jsonb_build_object('name',$3::text))`, currentUser(r).ID, id, name)
		return err
	})
	switch {
	case err == nil:
		http.Redirect(w, r, "/admin/products?deleted=1", http.StatusSeeOther)
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case stillUsed(err):
		if _, err := s.db.Exec(ctx, `UPDATE products SET status='archived',published_at=NULL,updated_at=now() WHERE id=$1`, id); err != nil {
			fail(err)
			return
		}
		s.audit(r, "product.archived", "product", id)
		http.Redirect(w, r, "/admin/products/"+r.PathValue("id")+"?archived=1", http.StatusSeeOther)
	default:
		fail(err)
	}
}

// adminOptionUpdate renames, hides, shows or deletes one option of a product.
func (s *Server) adminOptionUpdate(w http.ResponseWriter, r *http.Request) {
	skuID, err := parseID(r.PathValue("skuID"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ctx, action := r.Context(), r.FormValue("action")
	name := strings.Join(strings.Fields(r.FormValue("name")), " ")
	code := strings.ToUpper(strings.TrimSpace(r.FormValue("sku_code")))
	if action == "save" && (name == "" || len(name) > 120 || len(code) > 80 || !skuPattern.MatchString(code)) {
		http.Error(w, "Enter an option name, and a code of letters, numbers and dashes", http.StatusBadRequest)
		return
	}
	var productID int64
	var others, otherActive int
	var productStatus string
	conflict := ""
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// The product row is locked, so two requests cannot remove the last two
		// options at once.
		if err := tx.QueryRow(ctx, `SELECT p.id,p.status FROM products p WHERE p.id=(SELECT product_id FROM skus WHERE id=$1) FOR UPDATE`, skuID).Scan(&productID, &productStatus); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*)::int,(count(*) FILTER (WHERE status='active'))::int FROM skus WHERE product_id=$1 AND id<>$2`, productID, skuID).Scan(&others, &otherActive); err != nil {
			return err
		}
		statement, args := "", []any{skuID}
		switch action {
		case "save":
			statement, args = `UPDATE skus SET display_name=$2,sku_code=$3,updated_at=now() WHERE id=$1`, append(args, name, code)
		case "show":
			statement = `UPDATE skus SET status='active',updated_at=now() WHERE id=$1`
		case "hide", "delete":
			if productStatus == "published" && otherActive == 0 {
				conflict = "This is the only option on sale. Add another one first, or archive the product."
				return nil
			}
			if action == "hide" {
				statement = `UPDATE skus SET status='inactive',updated_at=now() WHERE id=$1`
				break
			}
			if others == 0 {
				conflict = "A product needs at least one option. Delete the product instead."
				return nil
			}
			// Locked first, as at checkout, so the two never wait for each other.
			if _, err := tx.Exec(ctx, `SELECT 1 FROM inventory_stock WHERE sku_id=$1 FOR UPDATE`, skuID); err != nil {
				return err
			}
			statement = `DELETE FROM skus WHERE id=$1`
		default:
			conflict = "Choose what to do with this option."
			return nil
		}
		if _, err := tx.Exec(ctx, statement, args...); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,entity_type,entity_id) VALUES($1,$2,'sku',$3)`, currentUser(r).ID, "sku."+action, skuID)
		return err
	})
	result := "saved"
	if action == "delete" && stillUsed(err) {
		// Ordered before, so hide it and keep it for those orders.
		_, err = s.db.Exec(ctx, `UPDATE skus SET status='inactive',updated_at=now() WHERE id=$1`, skuID)
		s.audit(r, "sku.hide", "sku", skuID)
		result = "hidden"
	}
	switch {
	case conflict != "":
		http.Error(w, conflict, http.StatusConflict)
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case isDuplicate(err):
		http.Error(w, "That option name or code is already used", http.StatusConflict)
	case err != nil:
		s.logger.Error("change option", "action", action, "error", err)
		http.Error(w, "Unable to change option", http.StatusInternalServerError)
	default:
		http.Redirect(w, r, "/admin/products/"+itoa(productID)+"?"+result+"=1", http.StatusSeeOther)
	}
}

// deliveryDetails reads and checks where an order goes.
func (s *Server) deliveryDetails(r *http.Request) (name, phone, address, state, problem string) {
	name = strings.TrimSpace(r.FormValue("shipping_name"))
	phone = strings.TrimSpace(r.FormValue("shipping_phone"))
	address = strings.TrimSpace(strings.ReplaceAll(r.FormValue("shipping_address"), "\r\n", "\n"))
	state = r.FormValue("shipping_state")
	_, known := indianStates[state]
	switch {
	case len(name) < 2 || utf8.RuneCountInString(name) > 100:
		problem = "Enter the name for the parcel"
	case len(phone) < 8 || len(phone) > 20 || !phonePattern.MatchString(phone):
		problem = "Enter a phone number we can call"
	case len(address) < 12 || utf8.RuneCountInString(address) > 500:
		problem = "Enter the full delivery address"
	case !known && (state != "" || s.cfg().SellerGSTIN != ""):
		problem = "Choose the delivery state"
	}
	return
}

// adminOrderDelivery corrects who and where an order goes to, until it is sent.
// Items and prices never change here, because the customer agreed to them.
func (s *Server) adminOrderDelivery(w http.ResponseWriter, r *http.Request) {
	name, phone, address, state, problem := s.deliveryDetails(r)
	if problem != "" {
		http.Error(w, problem, http.StatusBadRequest)
		return
	}
	action := orderAction{allowed: orderState.CanEditDelivery, update: `shipping_name=$2,shipping_phone=$3,shipping_address=$4,shipping_state=$5`, args: []any{name, phone, address, state}, audit: "order.delivery_updated", denied: "Delivery details can only be changed before the parcel is sent"}
	if s.applyOrderAction(w, r, action, 0) {
		http.Redirect(w, r, "/admin/orders/"+r.PathValue("number")+"?saved=1", http.StatusSeeOther)
	}
}

type itemChoice struct {
	SKUID                  int64
	Product, Variant, Code string
	Price                  int64
	Available              int
	Personalisable         bool
}

func (s *Server) adminOrderNew(w http.ResponseWriter, r *http.Request) { s.renderNewOrder(w, r, "") }

func (s *Server) renderNewOrder(w http.ResponseWriter, r *http.Request, problem string) {
	cart, err := s.loadCart(r, currentUser(r).ID)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	var found []itemChoice
	if err == nil && q != "" {
		var rows pgx.Rows
		rows, err = s.db.Query(r.Context(), `SELECT s.id,p.name,s.display_name,s.sku_code,sp.amount_minor,COALESCE(i.on_hand-i.reserved,0)::int,p.personalisable FROM skus s JOIN products p ON p.id=s.product_id JOIN sku_prices sp ON sp.sku_id=s.id AND sp.valid_until IS NULL LEFT JOIN inventory_stock i ON i.sku_id=s.id WHERE p.status='published' AND s.status='active' AND (strpos(lower(p.name),lower($1))>0 OR strpos(lower(s.sku_code),lower($1))>0) ORDER BY (COALESCE(i.on_hand-i.reserved,0)>0) DESC,p.name,s.display_name LIMIT 12`, q)
		if err == nil {
			found, err = pgx.CollectRows(rows, pgx.RowToStructByPos[itemChoice])
		}
	}
	if err != nil {
		s.logger.Error("load new order", "error", err)
		http.Error(w, "Unable to load the form", http.StatusInternalServerError)
		return
	}
	key := r.FormValue("idempotency_key")
	if key == "" {
		key = randomHex(16)
	}
	entered := map[string]string{}
	for _, field := range []string{"shipping_name", "shipping_phone", "shipping_address", "shipping_state", "email", "payment"} {
		entered[field] = r.FormValue(field)
	}
	if problem != "" {
		w.WriteHeader(http.StatusBadRequest)
	}
	s.render(w, "admin_new_order.html", pageData{Title: "New order — " + s.cfg().Name + " Admin", User: currentUser(r), Error: problem, Data: map[string]any{"Cart": cart, "Query": q, "Found": found, "Next": "/admin/orders/new?" + url.Values{"q": {q}}.Encode(), "Key": key, "Entered": entered}})
}

// counterEmail is the account that holds orders from people who gave no email.
// Nobody can sign in to it and nothing is ever sent to it.
const counterEmail = "shop-sales@counter.invalid"

// orderCustomer finds the customer by email, or creates an account they can claim
// later with "Forgot your password".
func orderCustomer(ctx context.Context, tx pgx.Tx, email, name string) (id int64, companyID *int64, business, created bool, err error) {
	unusable, err := bcrypt.GenerateFromPassword([]byte(randomHex(32)), bcrypt.DefaultCost)
	if err != nil {
		return
	}
	if email == "" {
		err = tx.QueryRow(ctx, `INSERT INTO users(email,password_hash,full_name,is_active) VALUES($1,$2,'Shop and phone sales',false) ON CONFLICT(email) DO UPDATE SET updated_at=now() RETURNING id`, counterEmail, string(unusable)).Scan(&id)
		return
	}
	tag, err := tx.Exec(ctx, `INSERT INTO users(email,password_hash,full_name) VALUES($1,$2,$3) ON CONFLICT(email) DO NOTHING`, email, string(unusable), name)
	if err != nil {
		return
	}
	created = tag.RowsAffected() == 1
	err = tx.QueryRow(ctx, `SELECT u.id,u.company_id,COALESCE(c.status='approved',false) FROM users u LEFT JOIN companies c ON c.id=u.company_id WHERE u.email=$1 AND u.role='customer' AND u.is_active`, email).Scan(&id, &companyID, &business)
	return
}

// adminOrderCreate places an order for someone who called or came to the shop.
func (s *Server) adminOrderCreate(w http.ResponseWriter, r *http.Request) {
	ctx, admin := r.Context(), currentUser(r)
	payment, key := r.FormValue("payment"), r.FormValue("idempotency_key")
	email := strings.ToLower(strings.TrimSpace(r.FormValue("email")))
	if parsed, err := mail.ParseAddress(email); email != "" && (err != nil || parsed.Address != email || len(email) > 254 || strings.HasSuffix(email, ".invalid")) {
		s.renderNewOrder(w, r, "That email address does not look right.")
		return
	}
	if len(key) < 16 || len(key) > 128 || (payment != "counter" && payment != "cod" && payment != "online") {
		s.renderNewOrder(w, r, "Choose how the customer pays.")
		return
	}
	if payment == "online" && email == "" {
		s.renderNewOrder(w, r, "To pay online, the customer needs an email address.")
		return
	}
	counter := payment == "counter"
	name, phone, address, state, problem := s.deliveryDetails(r)
	if counter {
		// Sold and handed over in the shop, so only what helps is asked for.
		problem = ""
		if name == "" {
			name = "Shop customer"
		}
		if phone == "" {
			phone = "Not given"
		}
		address, state = "Collected from the shop", ""
		if gstin := s.cfg().SellerGSTIN; gstin != "" {
			state = gstin[:2]
		}
	}
	if problem != "" {
		s.renderNewOrder(w, r, problem+".")
		return
	}
	var number string
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		customerID, companyID, business, created, err := orderCustomer(ctx, tx, email, name)
		if err != nil {
			return err
		}
		// Locking the administrator's cart makes a double tap wait, and then find
		// the order that the first tap made.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM carts WHERE user_id=$1 FOR UPDATE`, admin.ID); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `SELECT order_number FROM orders WHERE user_id=$1 AND idempotency_key=$2`, customerID, key).Scan(&number)
		if err == nil || !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var orderID int64
		orderID, number, err = s.placeOrder(ctx, tx, orderRequest{CartUserID: admin.ID, CustomerID: customerID, CompanyID: companyID, Business: business, Name: name, Phone: phone, Address: address, State: state, Key: key, NoDelivery: counter})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,entity_type,entity_id) VALUES($1,'order.created_by_shop','order',$2)`, admin.ID, orderID); err != nil {
			return err
		}
		event := "order.placed"
		switch payment {
		case "cod":
			event = "order.cod_approved"
			_, err = tx.Exec(ctx, `UPDATE orders SET payment_method='cod',cod_request='approved' WHERE id=$1`, orderID)
		case "counter":
			event = "order.counter_sale"
			if err = shipOrderStock(ctx, tx, orderID); err == nil {
				_, err = tx.Exec(ctx, `UPDATE orders SET payment_method='cod',cod_request='approved',payment_status='paid',status='delivered' WHERE id=$1`, orderID)
			}
			var missing invoiceProblem
			if err == nil {
				if err = s.issueInvoice(ctx, tx, orderID); errors.As(err, &missing) {
					err = nil // The invoice can be made later from the order page.
				}
			}
		}
		if err != nil {
			return err
		}
		if payment != "online" {
			if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,entity_type,entity_id) VALUES($1,$2,'order',$3)`, admin.ID, event, orderID); err != nil {
				return err
			}
		}
		if created {
			if err := s.queueEmail(ctx, tx, email, "Your account", "Hello "+name+",\n\nWe made an account for you when you ordered from us. To see your orders, choose a password here:\n\n"+s.cfg().StoreURL+"/forgot-password"); err != nil {
				return err
			}
		}
		return s.emailOrder(ctx, tx, orderID, event)
	})
	switch {
	case err == nil:
		http.Redirect(w, r, "/admin/orders/"+number+"?saved=1", http.StatusSeeOther)
	case isCartProblem(err):
		s.renderNewOrder(w, r, err.Error()+".")
	case errors.Is(err, pgx.ErrNoRows):
		s.renderNewOrder(w, r, "That email belongs to an administrator or a closed account. Use the customer's own email.")
	default:
		s.logger.Error("create order for customer", "error", err)
		http.Error(w, "Unable to create the order", http.StatusInternalServerError)
	}
}
