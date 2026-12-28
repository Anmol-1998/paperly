package httpserver

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var couponPattern = regexp.MustCompile(`^[A-Z0-9]{3,20}$`)

type Coupon struct {
	ID          int64
	Code        string
	Percent     *int
	AmountMinor *int64
	MinSubtotal int64
	MaxUses     *int
	LastDay     *time.Time
	Active      bool
	Used        int
}

// smallestCharge is the least an online payment can be, which is one rupee.
const smallestCharge = 100

// Off returns how much the coupon takes off a cart.
func (c Coupon) Off(subtotal int64) int64 {
	var off int64
	if c.Percent != nil {
		off = subtotal * int64(*c.Percent) / 100
	} else if c.AmountMinor != nil {
		off = *c.AmountMinor
	}
	return max(0, min(off, subtotal-smallestCharge))
}

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// couponDiscount works out what a code takes off, or explains why it cannot be
// used. A cancelled order gives the coupon back.
func couponDiscount(ctx context.Context, db rowQuerier, code string, userID int64, email string, subtotal int64, wholesale bool) (int64, string, error) {
	if code == "" || subtotal == 0 {
		return 0, "", nil
	}
	var c Coupon
	var over, usedByCustomer bool
	err := db.QueryRow(ctx, `SELECT percent,amount_minor,min_subtotal_minor,max_uses,is_active,COALESCE(last_day<(now() AT TIME ZONE 'Asia/Kolkata')::date,false),(SELECT count(*) FROM orders WHERE coupon_code=c.code AND status<>'cancelled')::int,EXISTS(SELECT 1 FROM orders o JOIN users u ON u.id=o.user_id WHERE o.coupon_code=c.code AND o.status<>'cancelled' AND (o.user_id=$2 OR ($3<>'' AND (lower(o.contact_email)=lower($3) OR u.email=$3::citext)))) FROM coupons c WHERE code=$1`, code, userID, email).Scan(&c.Percent, &c.AmountMinor, &c.MinSubtotal, &c.MaxUses, &c.Active, &over, &c.Used, &usedByCustomer)
	switch {
	case errors.Is(err, pgx.ErrNoRows), err == nil && !c.Active:
		return 0, "This coupon code is not valid.", nil
	case err != nil:
		return 0, "", err
	case over, c.MaxUses != nil && c.Used >= *c.MaxUses:
		return 0, "This coupon has ended.", nil
	case usedByCustomer:
		return 0, "You have already used this coupon.", nil
	case wholesale:
		return 0, "Coupons cannot be used together with wholesale prices.", nil
	case subtotal < c.MinSubtotal:
		return 0, "Add items worth " + formatMoney(c.MinSubtotal-subtotal) + " more to use this coupon.", nil
	}
	return c.Off(subtotal), "", nil
}

// addCoupon works out the coupon saved with the cart, for showing to a customer.
func (s *Server) addCoupon(ctx context.Context, v *CartView, u *User) error {
	if err := s.db.QueryRow(ctx, `SELECT coupon_code FROM carts WHERE user_id=$1`, u.ID).Scan(&v.Coupon); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	wholesale := false
	for _, x := range v.Items {
		wholesale = wholesale || x.AtWholesale
	}
	var err error
	v.Discount, v.CouponProblem, err = couponDiscount(ctx, s.db, v.Coupon, u.ID, u.Email, v.Subtotal, wholesale)
	v.Total -= v.Discount
	return err
}

// cartCoupon saves a coupon code with the cart, or removes it when left empty.
// The cart page then says whether the code can be used.
func (s *Server) cartCoupon(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(strings.TrimSpace(r.FormValue("coupon")))
	if code != "" {
		// Codes are short, so guessing them has to be slow.
		if !s.allowAuthAttempt(w, r, "coupon", 30) {
			return
		}
		if !couponPattern.MatchString(code) {
			http.Redirect(w, r, "/cart?coupon=unknown", http.StatusSeeOther)
			return
		}
	}
	if _, err := s.db.Exec(r.Context(), `UPDATE carts SET coupon_code=$2,updated_at=now() WHERE user_id=$1`, currentUser(r).ID, code); err != nil {
		s.logger.Error("save coupon", "error", err)
		http.Error(w, "Unable to save the coupon", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/cart", http.StatusSeeOther)
}

func (s *Server) adminCoupons(w http.ResponseWriter, r *http.Request) {
	s.renderCoupons(w, r, "")
}

func (s *Server) renderCoupons(w http.ResponseWriter, r *http.Request, problem string) {
	rows, err := s.db.Query(r.Context(), `SELECT id,code,percent,amount_minor,min_subtotal_minor,max_uses,last_day,is_active,(SELECT count(*) FROM orders WHERE coupon_code=c.code AND status<>'cancelled')::int FROM coupons c ORDER BY is_active DESC,id DESC LIMIT 200`)
	var coupons []Coupon
	if err == nil {
		coupons, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Coupon])
	}
	if err != nil {
		s.logger.Error("load coupons", "error", err)
		http.Error(w, "Unable to load coupons", http.StatusInternalServerError)
		return
	}
	s.render(w, "admin_coupons.html", pageData{Title: "Coupons — " + s.cfg().Name + " Admin", User: currentUser(r), Error: problem, Data: coupons})
}

func (s *Server) adminCouponCreate(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(strings.TrimSpace(r.FormValue("code")))
	if !couponPattern.MatchString(code) {
		s.renderCoupons(w, r, "Use 3 to 20 letters and numbers for the code, without spaces.")
		return
	}
	var percent *int
	var amount *int64
	if r.FormValue("kind") == "percent" {
		v, ok := intField(r, "value", 1, 90)
		if !ok {
			s.renderCoupons(w, r, "Enter a whole number from 1 to 90 for a percentage.")
			return
		}
		percent = &v
	} else {
		v, ok := priceField(r, "value")
		if !ok {
			s.renderCoupons(w, r, "Enter how many rupees to take off.")
			return
		}
		amount = &v
	}
	var minimum int64
	var maxUses *int
	var lastDay *time.Time
	if r.FormValue("minimum") != "" {
		v, ok := priceField(r, "minimum")
		if !ok {
			s.renderCoupons(w, r, "Check the smallest order amount.")
			return
		}
		minimum = v
	}
	if r.FormValue("max_uses") != "" {
		v, ok := intField(r, "max_uses", 1, 1000000)
		if !ok {
			s.renderCoupons(w, r, "Check how many times it can be used.")
			return
		}
		maxUses = &v
	}
	if raw := r.FormValue("last_day"); raw != "" {
		v, err := time.Parse(time.DateOnly, raw)
		if err != nil {
			s.renderCoupons(w, r, "Check the last day.")
			return
		}
		lastDay = &v
	}
	var id int64
	err := s.db.QueryRow(r.Context(), `INSERT INTO coupons(code,percent,amount_minor,min_subtotal_minor,max_uses,last_day) VALUES($1,$2,$3,$4,$5,$6) RETURNING id`, code, percent, amount, minimum, maxUses, lastDay).Scan(&id)
	if isDuplicate(err) {
		s.renderCoupons(w, r, "There is already a coupon with that code.")
		return
	}
	if err != nil {
		s.logger.Error("create coupon", "error", err)
		http.Error(w, "Unable to save the coupon", http.StatusInternalServerError)
		return
	}
	s.audit(r, "coupon.created", "coupon", id)
	http.Redirect(w, r, "/admin/coupons", http.StatusSeeOther)
}

// adminCouponSwitch turns a coupon on or off. Coupons are never deleted, because
// past orders name them.
func (s *Server) adminCouponSwitch(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r.PathValue("id"))
	if err == nil {
		_, err = s.db.Exec(r.Context(), `UPDATE coupons SET is_active=$2 WHERE id=$1`, id, r.FormValue("active") == "1")
	}
	if err != nil {
		http.Error(w, "Unable to save the coupon", http.StatusBadRequest)
		return
	}
	s.audit(r, "coupon.switched", "coupon", id)
	http.Redirect(w, r, "/admin/coupons", http.StatusSeeOther)
}
