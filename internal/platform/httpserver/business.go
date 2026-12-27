package httpserver

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

const (
	maxCustomerQuantity = 99
	maxBusinessQuantity = 5000
)

func (u *User) MaxQuantity() int {
	if u != nil && (u.Business || u.Role == "admin") {
		return maxBusinessQuantity
	}
	return maxCustomerQuantity
}

// Wholesale is the business price of an option, from a minimum quantity.
type Wholesale struct {
	Price int64
	From  int
}

// unitPrice returns what one item costs. quantity counts every line of the same
// option, so different printed names still add up to a wholesale quantity.
func unitPrice(business bool, price int64, wholesale Wholesale, quantity int) int64 {
	if business && wholesale.Price > 0 && wholesale.Price < price && quantity >= wholesale.From {
		return wholesale.Price
	}
	return price
}

var gstinPattern = regexp.MustCompile(`^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][0-9A-Z]Z[0-9A-Z]$`)

// validGSTIN checks the format, the state and the check character, which catches
// typing mistakes. It does not prove that the number is registered.
func validGSTIN(v string) bool {
	if !gstinPattern.MatchString(v) {
		return false
	}
	if _, ok := indianStates[v[:2]]; !ok {
		return false
	}
	return gstinCheck(v[:14]) == v[14]
}

func gstinCheck(first14 string) byte {
	const symbols = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	sum := 0
	for i := range first14 {
		product := strings.IndexByte(symbols, first14[i]) * (1 + i%2)
		sum += product/36 + product%36
	}
	return symbols[(36-sum%36)%36]
}

type companyView struct {
	ID                                 int64
	Name, GSTIN, Phone, Status, Person string
	Email                              string
	Applied                            time.Time
}

const companyQuery = `SELECT c.id,c.name,c.gstin,c.phone,c.status,u.full_name,u.email::text,c.created_at FROM companies c JOIN users u ON u.company_id=c.id`

func (s *Server) businessPage(w http.ResponseWriter, r *http.Request) { s.renderBusiness(w, r, "") }

func (s *Server) renderBusiness(w http.ResponseWriter, r *http.Request, message string) {
	rows, err := s.db.Query(r.Context(), companyQuery+` WHERE u.id=$1`, currentUser(r).ID)
	var found []companyView
	if err == nil {
		found, err = pgx.CollectRows(rows, pgx.RowToStructByPos[companyView])
	}
	if err != nil {
		s.logger.Error("load company", "error", err)
		http.Error(w, "Unable to load business account", http.StatusInternalServerError)
		return
	}
	company := companyView{}
	if len(found) > 0 {
		company = found[0]
	}
	if message != "" {
		company.Name, company.GSTIN, company.Phone = r.FormValue("name"), r.FormValue("gstin"), r.FormValue("phone")
		w.WriteHeader(http.StatusBadRequest)
	}
	s.render(w, "business.html", pageData{Title: "Business account — " + s.cfg().Name, User: currentUser(r), Error: message, Data: company})
}

func (s *Server) businessApply(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.FormValue("name"))
	gstin := strings.ToUpper(strings.TrimSpace(r.FormValue("gstin")))
	phone := strings.TrimSpace(r.FormValue("phone"))
	switch {
	case utf8.RuneCountInString(name) < 2 || utf8.RuneCountInString(name) > 120:
		s.renderBusiness(w, r, "Enter the business or school name.")
		return
	case !validGSTIN(gstin):
		s.renderBusiness(w, r, "That GSTIN does not look right. Check all 15 letters and numbers.")
		return
	case !phonePattern.MatchString(phone):
		s.renderBusiness(w, r, "Enter a phone number we can call.")
		return
	}
	ctx, user := r.Context(), currentUser(r)
	errSettled := errors.New("already decided")
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var companyID *int64
		if err := tx.QueryRow(ctx, `SELECT company_id FROM users WHERE id=$1 FOR UPDATE`, user.ID).Scan(&companyID); err != nil {
			return err
		}
		if companyID == nil {
			var id int64
			if err := tx.QueryRow(ctx, `INSERT INTO companies(name,gstin,phone) VALUES($1,$2,$3) RETURNING id`, name, gstin, phone).Scan(&id); err != nil {
				return err
			}
			companyID = &id
			if _, err := tx.Exec(ctx, `UPDATE users SET company_id=$2 WHERE id=$1`, user.ID, id); err != nil {
				return err
			}
		} else {
			// An approved business cannot swap its details without a new decision.
			tag, err := tx.Exec(ctx, `UPDATE companies SET name=$2,gstin=$3,phone=$4,status='waiting',updated_at=now() WHERE id=$1 AND status<>'approved'`, *companyID, name, gstin, phone)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return errSettled
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,entity_type,entity_id) VALUES($1,'company.applied','company',$2)`, user.ID, *companyID); err != nil {
			return err
		}
		return s.queueEmail(ctx, tx, s.cfg().SupportEmail, "Business account request: "+name, name+" (GSTIN "+gstin+") wants a business account.\n\nDecide here: "+s.cfg().StoreURL+"/admin/businesses")
	})
	if isDuplicate(err) {
		s.renderBusiness(w, r, "A business account with that GSTIN already exists. Please contact us.")
		return
	}
	if err != nil && !errors.Is(err, errSettled) {
		s.logger.Error("apply for business account", "error", err)
		http.Error(w, "Unable to send the request", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/business", http.StatusSeeOther)
}

func (s *Server) adminBusinesses(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), companyQuery+` ORDER BY c.status='waiting' DESC,c.created_at DESC LIMIT 200`)
	var companies []companyView
	if err == nil {
		companies, err = pgx.CollectRows(rows, pgx.RowToStructByPos[companyView])
	}
	if err != nil {
		s.logger.Error("load companies", "error", err)
		http.Error(w, "Unable to load businesses", http.StatusInternalServerError)
		return
	}
	s.render(w, "admin_businesses.html", pageData{Title: "Businesses — " + s.cfg().Name + " Admin", User: currentUser(r), Data: companies})
}

func (s *Server) adminBusinessDecide(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r.PathValue("id"))
	status := r.FormValue("status")
	if err != nil || (status != "approved" && status != "declined") {
		http.Error(w, "Invalid decision", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var name, email string
		err := tx.QueryRow(ctx, `UPDATE companies c SET status=$2,updated_at=now() FROM users u WHERE c.id=$1 AND u.company_id=c.id AND c.status<>$2 RETURNING c.name,u.email::text`, id, status).Scan(&name, &email)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,entity_type,entity_id) VALUES($1,$2,'company',$3)`, currentUser(r).ID, "company."+status, id); err != nil {
			return err
		}
		if status == "approved" {
			return s.queueEmail(ctx, tx, email, "Your business account is ready", name+" can now buy at wholesale prices. Sign in to see them.")
		}
		return s.queueEmail(ctx, tx, email, "Your business account", "We could not approve a business account for "+name+". You can still buy at our normal prices, or reply to us with any questions.")
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.logger.Error("decide business account", "error", err)
		http.Error(w, "Unable to save the decision", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/businesses", http.StatusSeeOther)
}

// saveWholesale sets or clears the wholesale price of an option.
func saveWholesale(ctx context.Context, tx pgx.Tx, skuID int64, w Wholesale) error {
	if w.Price == 0 {
		_, err := tx.Exec(ctx, `DELETE FROM sku_wholesale WHERE sku_id=$1`, skuID)
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO sku_wholesale(sku_id,amount_minor,min_quantity) VALUES($1,$2,$3) ON CONFLICT(sku_id) DO UPDATE SET amount_minor=EXCLUDED.amount_minor,min_quantity=EXCLUDED.min_quantity`, skuID, w.Price, w.From)
	return err
}
