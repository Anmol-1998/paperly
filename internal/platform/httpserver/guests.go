package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
)

// guestDomain ends the made-up address of every guest. Nothing is sent to it, and
// nobody can sign in with it. The .invalid ending can never be a real domain.
const guestDomain = "@guest.invalid"

func validEmail(v string) bool {
	parsed, err := mail.ParseAddress(v)
	return err == nil && parsed.Address == v && len(v) <= 254 && !strings.HasSuffix(v, ".invalid")
}

// allowGuest lets someone without an account start a cart. They get a guest
// customer and a session, so everything after this works as it does for everyone.
func (s *Server) allowGuest(next http.HandlerFunc) http.HandlerFunc {
	signedIn := s.verifyCSRF(next)
	return func(w http.ResponseWriter, r *http.Request) {
		if currentUser(r) != nil {
			signedIn(w, r)
			return
		}
		// There is no session to hold a token yet. Another website must not be able
		// to start one, because that would replace the visitor's own session.
		if err := http.NewCrossOriginProtection().Check(r); err != nil {
			http.Error(w, "Open the shop and try again.", http.StatusForbidden)
			return
		}
		if !s.allowAuthAttempt(w, r, "guest", 30) {
			return
		}
		name := randomHex(16)
		if name == "" {
			http.Error(w, "Unable to start a cart", http.StatusInternalServerError)
			return
		}
		guest := &User{Email: "guest-" + name + guestDomain, FullName: "Guest", Role: "customer", Guest: true}
		// "!" is not a possible password hash, so no password can match it.
		err := s.db.QueryRow(r.Context(), `INSERT INTO users(email,password_hash,full_name,is_guest) VALUES($1,'!',$2,true) RETURNING id`, guest.Email, guest.FullName).Scan(&guest.ID)
		if err == nil {
			err = s.createSession(w, r, guest.ID)
		}
		if err != nil {
			s.logger.Error("start guest cart", "error", err)
			http.Error(w, "Unable to start a cart", http.StatusInternalServerError)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey, guest)))
	}
}

// requireAccount is for pages that need a real account.
func (s *Server) requireAccount(next http.HandlerFunc) http.HandlerFunc {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request) {
		if currentUser(r).Guest {
			http.Redirect(w, r, "/login?next="+url.QueryEscape(safeNext(r.URL.RequestURI())), http.StatusSeeOther)
			return
		}
		next(w, r)
	})
}

// joinGuest moves a guest's cart, orders and reviews to the account they signed in
// to. The caller has checked both the guest's session and the account's password.
func (s *Server) joinGuest(ctx context.Context, guestID, accountID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND is_guest) AND EXISTS(SELECT 1 FROM users WHERE id=$2 AND role='customer' AND NOT is_guest)`, guestID, accountID).Scan(&ok); err != nil || !ok {
			// An administrator's cart is used for phone orders, so it stays as it is.
			return err
		}
		for _, step := range []string{
			`INSERT INTO carts(user_id,coupon_code) SELECT $2::bigint,coupon_code FROM carts WHERE user_id=$1 ON CONFLICT(user_id) DO UPDATE SET coupon_code=CASE WHEN EXCLUDED.coupon_code<>'' THEN EXCLUDED.coupon_code ELSE carts.coupon_code END,updated_at=now()`,
			// The larger quantity wins. Adding them up could surprise someone who
			// filled the same cart twice.
			`INSERT INTO cart_items(cart_id,sku_id,print_name,quantity) SELECT mine.id,ci.sku_id,ci.print_name,ci.quantity FROM carts theirs JOIN cart_items ci ON ci.cart_id=theirs.id JOIN carts mine ON mine.user_id=$2 WHERE theirs.user_id=$1 ON CONFLICT(cart_id,sku_id,print_name) DO UPDATE SET quantity=GREATEST(cart_items.quantity,EXCLUDED.quantity),updated_at=now()`,
			`UPDATE orders SET user_id=$2,guest_key='',updated_at=now() WHERE user_id=$1`,
			`UPDATE audit_events SET actor_user_id=$2 WHERE actor_user_id=$1`,
			`UPDATE reviews v SET user_id=$2 WHERE user_id=$1 AND NOT EXISTS(SELECT 1 FROM reviews WHERE user_id=$2 AND product_id=v.product_id)`,
			`DELETE FROM users WHERE id=$1 AND $2::bigint>0`,
		} {
			if _, err := tx.Exec(ctx, step, guestID, accountID); err != nil {
				return err
			}
		}
		return nil
	})
}

// openGuestOrder follows the private link in a guest's emails.
func (s *Server) openGuestOrder(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	number, key := r.PathValue("number"), r.FormValue("key")
	page := "/orders/" + url.PathEscape(number)
	var userID int64
	err := pgx.ErrNoRows
	if key != "" {
		err = s.db.QueryRow(r.Context(), `SELECT o.user_id FROM orders o JOIN users u ON u.id=o.user_id WHERE o.order_number=$1 AND o.guest_key=$2 AND u.is_guest`, number, key).Scan(&userID)
	}
	u := currentUser(r)
	switch {
	case errors.Is(err, pgx.ErrNoRows), err == nil && u != nil && u.ID == userID:
		// The order may have moved to an account since, which then has to sign in.
		http.Redirect(w, r, page, http.StatusSeeOther)
	case err != nil:
		s.logger.Error("open guest order", "error", err)
		http.Error(w, "Unable to open the order", http.StatusInternalServerError)
	case u != nil && !u.Guest:
		http.Error(w, "You are signed in to an account. Sign out, then open this link again.", http.StatusConflict)
	default:
		if err := s.createSession(w, r, userID); err != nil {
			http.Error(w, "Unable to open the order", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, page, http.StatusSeeOther)
	}
}

// RemoveOldGuests deletes guests who left without ordering, once their session has
// ended.
func (s *Server) RemoveOldGuests(ctx context.Context) error {
	_, err := s.db.Exec(ctx, `DELETE FROM users u WHERE is_guest AND created_at<now()-interval '8 days' AND NOT EXISTS(SELECT 1 FROM orders WHERE user_id=u.id) AND NOT EXISTS(SELECT 1 FROM audit_events WHERE actor_user_id=u.id) AND NOT EXISTS(SELECT 1 FROM user_sessions WHERE user_id=u.id AND expires_at>now())`)
	return err
}
