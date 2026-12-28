package httpserver

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// orderRequest is everything needed to turn a cart into an order. The cart can
// belong to someone else than the customer: an administrator fills their own
// cart when they place an order for a caller or a visitor in the shop.
type orderRequest struct {
	CartUserID, CustomerID           int64
	CompanyID                        *int64
	Business                         bool
	Name, Phone, Address, State, Key string
	PONumber                         string
	ExpectedTotal                    string // What the customer saw, or empty to skip the check.
	NoDelivery                       bool   // Handed over in the shop, so nothing to charge for.
	Coupon                           bool   // Use the coupon saved with the cart.
	ContactEmail, GuestKey           string // Only for guests.
}

var (
	errCartEmpty   = errors.New("Add at least one item first")
	errCartStock   = errors.New("An item is no longer available in that quantity")
	errCartGone    = errors.New("An item in the cart is no longer sold. Remove it to continue")
	errCartChanged = errors.New("The cart changed")
	errCouponGone  = errors.New("The coupon can no longer be used")
	errNoNumber    = errors.New("unable to create an order number")
)

// placeOrder creates the order, reserves its stock and empties the cart. The
// stock rows are locked in SKU order, so checkouts queue instead of deadlocking.
func (s *Server) placeOrder(ctx context.Context, tx pgx.Tx, in orderRequest) (int64, string, error) {
	rows, err := tx.Query(ctx, `SELECT s.id,p.name,s.sku_code,s.display_name,sp.amount_minor,ci.quantity,i.on_hand,i.reserved,ci.print_name,COALESCE(sw.amount_minor,0),COALESCE(sw.min_quantity,0),p.status='published' AND s.status='active' FROM carts c JOIN cart_items ci ON ci.cart_id=c.id JOIN skus s ON s.id=ci.sku_id JOIN products p ON p.id=s.product_id JOIN sku_prices sp ON sp.sku_id=s.id AND sp.valid_until IS NULL JOIN inventory_stock i ON i.sku_id=s.id LEFT JOIN sku_wholesale sw ON sw.sku_id=s.id WHERE c.user_id=$1 ORDER BY s.id,ci.print_name FOR UPDATE OF i`, in.CartUserID)
	if err != nil {
		return 0, "", err
	}
	type line struct {
		ID                     int64
		Product, Code, Variant string
		Price                  int64
		Quantity               int
		OnHand, Reserved       int
		PrintName              string
		WholesalePrice         int64
		WholesaleFrom          int
		OnSale                 bool
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[line])
	if err != nil {
		return 0, "", err
	}
	if len(items) == 0 {
		return 0, "", errCartEmpty
	}
	wanted := map[int64]int{}
	for _, x := range items {
		if !x.OnSale {
			return 0, "", errCartGone
		}
		wanted[x.ID] += x.Quantity
		if wanted[x.ID] > x.OnHand-x.Reserved {
			return 0, "", errCartStock
		}
	}
	var subtotal int64
	for i := range items {
		x := &items[i]
		x.Price = unitPrice(in.Business, x.Price, Wholesale{x.WholesalePrice, x.WholesaleFrom}, wanted[x.ID])
		subtotal += x.Price * int64(x.Quantity)
	}
	var coupon string
	var discount int64
	if in.Coupon {
		if err := tx.QueryRow(ctx, `SELECT coupon_code FROM carts WHERE user_id=$1`, in.CartUserID).Scan(&coupon); err != nil {
			return 0, "", err
		}
	}
	if coupon != "" {
		// Orders using the same coupon queue here, so its limit cannot be passed.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM coupons WHERE code=$1 FOR UPDATE`, coupon); err != nil {
			return 0, "", err
		}
		wholesale := false
		for _, x := range items {
			wholesale = wholesale || in.Business && x.Price == x.WholesalePrice
		}
		var problem string
		discount, problem, err = couponDiscount(ctx, tx, coupon, in.CustomerID, in.ContactEmail, subtotal, wholesale)
		if err != nil {
			return 0, "", err
		}
		if problem != "" {
			return 0, "", errCouponGone
		}
	}
	shipping := s.shippingFor(subtotal)
	if in.NoDelivery {
		shipping = 0
	}
	// A price change or a deleted item must never alter an order unseen.
	if in.ExpectedTotal != "" && in.ExpectedTotal != itoa(subtotal+shipping-discount) {
		return 0, "", errCartChanged
	}
	suffix := randomHex(4)
	if suffix == "" {
		return 0, "", errNoNumber
	}
	number := "PPR-" + time.Now().Format("20060102") + "-" + strings.ToUpper(suffix)
	var orderID int64
	if err := tx.QueryRow(ctx, `INSERT INTO orders(order_number,user_id,subtotal_minor,shipping_minor,total_minor,shipping_name,shipping_phone,shipping_address,idempotency_key,shipping_state,po_number,coupon_code,discount_minor,contact_email,guest_key,company_id,company_name,buyer_gstin) SELECT $1::text,$2::bigint,$3::bigint,$4::bigint,$5::bigint,$6::text,$7::text,$8::text,$9::text,$10::text,$11::text,$13::text,$14::bigint,$15::text,$16::text,c.id,COALESCE(c.name,''),COALESCE(c.gstin,'') FROM (SELECT 1) one LEFT JOIN companies c ON c.id=$12::bigint AND c.status='approved' RETURNING id`, number, in.CustomerID, subtotal, shipping, subtotal+shipping-discount, in.Name, in.Phone, in.Address, in.Key, in.State, in.PONumber, in.CompanyID, coupon, discount, in.ContactEmail, in.GuestKey).Scan(&orderID); err != nil {
		return 0, "", err
	}
	for _, x := range items {
		if _, err := tx.Exec(ctx, `INSERT INTO order_items(order_id,sku_id,sku_code,product_name,variant_name,unit_price_minor,quantity,line_total_minor,print_name) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, orderID, x.ID, x.Code, x.Product, x.Variant, x.Price, x.Quantity, x.Price*int64(x.Quantity), x.PrintName); err != nil {
			return 0, "", err
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory_stock SET reserved=reserved+$2,version=version+1,updated_at=now() WHERE sku_id=$1`, x.ID, x.Quantity); err != nil {
			return 0, "", err
		}
	}
	_, err = tx.Exec(ctx, `DELETE FROM cart_items USING carts WHERE cart_items.cart_id=carts.id AND carts.user_id=$1`, in.CartUserID)
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE carts SET coupon_code='' WHERE user_id=$1`, in.CartUserID)
	}
	return orderID, number, err
}

func isCartProblem(err error) bool {
	return errors.Is(err, errCartStock) || errors.Is(err, errCartGone) || errors.Is(err, errCartEmpty)
}
