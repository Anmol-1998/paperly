package httpserver

import (
	"errors"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	notSlug     = regexp.MustCompile(`[^a-z0-9]+`)
)

func slugify(v string) string {
	return strings.Trim(notSlug.ReplaceAllString(strings.ToLower(v), "-"), "-")
}

func isDuplicate(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// audit records a change that is already saved. A failure is logged, not shown.
func (s *Server) audit(r *http.Request, action, entity string, id int64) {
	if _, err := s.db.Exec(r.Context(), `INSERT INTO audit_events(actor_user_id,action,entity_type,entity_id) VALUES($1,$2,$3,$4)`, currentUser(r).ID, action, entity, id); err != nil {
		s.logger.Error("record audit event", "action", action, "error", err)
	}
}

// priceField reads a price typed in rupees.
func priceField(r *http.Request, name string) (int64, bool) {
	price, err := parseRupees(r.FormValue(name))
	return price, err == nil && price > 0
}

func (s *Server) adminVariantCreate(w http.ResponseWriter, r *http.Request) {
	productID, err := parseID(r.PathValue("id"))
	code := strings.ToUpper(strings.TrimSpace(r.FormValue("sku_code")))
	name := strings.TrimSpace(r.FormValue("variant_name"))
	price, priceOK := priceField(r, "price")
	stock, stockOK := intField(r, "stock", 0, 1000000)
	if err != nil || !skuPattern.MatchString(code) || len(code) > 80 || name == "" || len(name) > 120 || !priceOK || !stockOK {
		http.Error(w, "Check the option's code, name, price and stock", http.StatusBadRequest)
		return
	}
	fail := func(err error) {
		if isDuplicate(err) {
			http.Error(w, "That option name or code is already used", http.StatusConflict)
			return
		}
		s.logger.Error("create variant", "error", err)
		http.Error(w, "Unable to add option", http.StatusInternalServerError)
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		fail(err)
		return
	}
	defer tx.Rollback(r.Context())
	var skuID int64
	if err := tx.QueryRow(r.Context(), `INSERT INTO skus(product_id,sku_code,display_name,variant_signature) VALUES($1,$2,$3,$4) RETURNING id`, productID, code, name, "option="+slugify(name)+"-"+slugify(code)).Scan(&skuID); err != nil {
		fail(err)
		return
	}
	if _, err := tx.Exec(r.Context(), `INSERT INTO sku_prices(sku_id,amount_minor) VALUES($1,$2)`, skuID, price); err != nil {
		fail(err)
		return
	}
	if _, err := tx.Exec(r.Context(), `INSERT INTO inventory_stock(sku_id,on_hand) VALUES($1,$2)`, skuID, stock); err != nil {
		fail(err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		fail(err)
		return
	}
	s.audit(r, "sku.created", "sku", skuID)
	http.Redirect(w, r, "/admin/products/"+r.PathValue("id")+"?saved=1", http.StatusSeeOther)
}

type listEntry struct {
	ID         int64
	Name, Slug string
	Active     bool
	Products   int
}

// catalogueLists are the only table names used to build the queries below.
var catalogueLists = map[string]string{"categories": "category_id", "brands": "brand_id"}

func (s *Server) adminLists(w http.ResponseWriter, r *http.Request) {
	data := map[string][]listEntry{}
	for table, column := range catalogueLists {
		rows, err := s.db.Query(r.Context(), `SELECT t.id,t.name,t.slug,t.is_active,(SELECT count(*) FROM products p WHERE p.`+column+`=t.id)::int FROM `+table+` t ORDER BY t.is_active DESC,t.name LIMIT 300`)
		if err == nil {
			data[table], err = pgx.CollectRows(rows, pgx.RowToStructByPos[listEntry])
		}
		if err != nil {
			s.logger.Error("load catalogue lists", "error", err)
			http.Error(w, "Unable to load lists", http.StatusInternalServerError)
			return
		}
	}
	s.render(w, "admin_lists.html", pageData{Title: "Categories and brands — " + s.cfg().Name + " Admin", User: currentUser(r), Data: data})
}

func (s *Server) adminListSave(w http.ResponseWriter, r *http.Request) {
	table := r.PathValue("list")
	if _, ok := catalogueLists[table]; !ok {
		http.NotFound(w, r)
		return
	}
	var err error
	if id := r.FormValue("id"); id != "" && r.FormValue("name") != "" {
		// The web address stays the same, so existing links keep working.
		name := strings.TrimSpace(r.FormValue("name"))
		if slugify(name) == "" || len(name) > 80 {
			http.Error(w, "Enter a name with letters or numbers", http.StatusBadRequest)
			return
		}
		_, err = s.db.Exec(r.Context(), `UPDATE `+table+` SET name=$2 WHERE id=$1::bigint`, id, name)
	} else if id != "" {
		_, err = s.db.Exec(r.Context(), `UPDATE `+table+` SET is_active=NOT is_active WHERE id=$1::bigint`, id)
	} else {
		name := strings.TrimSpace(r.FormValue("name"))
		slug := slugify(name)
		if slug == "" || len(name) > 80 {
			http.Error(w, "Enter a name with letters or numbers", http.StatusBadRequest)
			return
		}
		_, err = s.db.Exec(r.Context(), `INSERT INTO `+table+`(name,slug) VALUES($1,$2)`, name, slug)
	}
	if isDuplicate(err) {
		http.Error(w, "That name is already used", http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, "Unable to save", http.StatusBadRequest)
		return
	}
	s.audit(r, table+".updated", table, 0)
	http.Redirect(w, r, "/admin/lists", http.StatusSeeOther)
}

type customerRow struct {
	Name, Email string
	Joined      time.Time
	Orders      int
	Paid        int64
}

func (s *Server) adminCustomers(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	rows, err := s.db.Query(r.Context(), `SELECT u.full_name,CASE WHEN u.is_guest THEN max(o.contact_email)||' (guest)' ELSE u.email::text END,u.created_at,count(o.id)::int,COALESCE(sum(o.total_minor) FILTER (WHERE o.payment_status='paid'),0)::bigint FROM users u LEFT JOIN orders o ON o.user_id=u.id WHERE u.role='customer' AND ($1='' OR strpos(lower(u.full_name),lower($1))>0 OR strpos(lower(u.email::text||' '||COALESCE(o.contact_email,'')),lower($1))>0) GROUP BY u.id HAVING NOT u.is_guest OR count(o.id)>0 ORDER BY u.created_at DESC LIMIT 200`, q)
	var customers []customerRow
	if err == nil {
		customers, err = pgx.CollectRows(rows, pgx.RowToStructByPos[customerRow])
	}
	if err != nil {
		s.logger.Error("load customers", "error", err)
		http.Error(w, "Unable to load customers", http.StatusInternalServerError)
		return
	}
	s.render(w, "admin_customers.html", pageData{Title: "Customers — " + s.cfg().Name + " Admin", User: currentUser(r), Data: map[string]any{"Customers": customers, "Query": q}})
}

type feedbackRow struct {
	Email, Comment string
	Rating         int
	At             time.Time
}

func (s *Server) adminFeedback(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), `SELECT email,comment,rating,created_at FROM feedback ORDER BY created_at DESC LIMIT 200`)
	var entries []feedbackRow
	if err == nil {
		entries, err = pgx.CollectRows(rows, pgx.RowToStructByPos[feedbackRow])
	}
	if err != nil {
		http.Error(w, "Unable to load feedback", http.StatusInternalServerError)
		return
	}
	s.render(w, "admin_feedback.html", pageData{Title: "Feedback — " + s.cfg().Name + " Admin", User: currentUser(r), Data: entries})
}

func (s *Server) feedbackPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, "feedback.html", pageData{Title: "Feedback — " + s.cfg().Name, User: currentUser(r), Data: map[string]any{"Sent": r.URL.Query().Get("sent") != ""}})
}

func (s *Server) feedbackSend(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAttempt(w, r, "feedback", 10) {
		return
	}
	email := strings.TrimSpace(r.FormValue("email"))
	comment := strings.TrimSpace(r.FormValue("comment"))
	rating, ok := intField(r, "rating", 1, 5)
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || len(email) > 254 || !ok || utf8.RuneCountInString(comment) > 2000 {
		http.Error(w, "Enter your email and choose a rating", http.StatusBadRequest)
		return
	}
	var userID *int64
	if u := currentUser(r); u != nil {
		userID = &u.ID
	}
	if _, err := s.db.Exec(r.Context(), `INSERT INTO feedback(user_id,email,rating,comment) VALUES($1,$2,$3,$4)`, userID, email, rating, comment); err != nil {
		http.Error(w, "Unable to send feedback", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/feedback?sent=1", http.StatusSeeOther)
}
