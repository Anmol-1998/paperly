package httpserver

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

type Review struct {
	ID              int64
	Rating          int
	Comment, Author string
	At              time.Time
}

type ProductReviews struct {
	Shown     []Review
	Count     int
	Average   float64
	CanReview bool // Someone who received the product and has not reviewed it.
	Reviewed  bool
	Waiting   bool // Their own review is not shown yet.
}

// Stars rounds the average to whole stars.
func (p ProductReviews) Stars() int { return int(p.Average + 0.5) }

func stars(n int) string {
	n = max(0, min(n, 5))
	return strings.Repeat("★", n) + strings.Repeat("☆", 5-n)
}

const receivedProduct = `EXISTS(SELECT 1 FROM orders o JOIN order_items oi ON oi.order_id=o.id JOIN skus k ON k.id=oi.sku_id WHERE o.user_id=$2 AND o.status='delivered' AND k.product_id=$1)`

func (s *Server) productReviews(ctx context.Context, productID int64, u *User) (ProductReviews, error) {
	var out ProductReviews
	var userID int64
	if u != nil {
		userID = u.ID
	}
	if err := s.db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status='shown')::int,COALESCE(avg(rating) FILTER (WHERE status='shown'),0)::float8,COALESCE(bool_or(user_id=$2),false),COALESCE(bool_or(user_id=$2 AND status='waiting'),false),`+receivedProduct+` FROM reviews WHERE product_id=$1`, productID, userID).Scan(&out.Count, &out.Average, &out.Reviewed, &out.Waiting, &out.CanReview); err != nil {
		return out, err
	}
	out.CanReview = out.CanReview && !out.Reviewed
	rows, err := s.db.Query(ctx, `SELECT id,rating,comment,author,created_at FROM reviews WHERE product_id=$1 AND status='shown' ORDER BY id DESC LIMIT 20`, productID)
	if err == nil {
		out.Shown, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Review])
	}
	return out, err
}

// reviewSend saves a review from someone who received the product. It is shown
// after an administrator has read it.
func (s *Server) reviewSend(w http.ResponseWriter, r *http.Request) {
	u, slug := currentUser(r), r.PathValue("slug")
	rating, ok := intField(r, "rating", 1, 5)
	comment := strings.TrimSpace(r.FormValue("comment"))
	if !ok || utf8.RuneCountInString(comment) > 1000 {
		http.Error(w, "Choose 1 to 5 stars, and use up to 1000 characters", http.StatusBadRequest)
		return
	}
	// Only the first name is shown.
	author, _, _ := strings.Cut(strings.TrimSpace(u.FullName), " ")
	var id int64
	err := s.db.QueryRow(r.Context(), `INSERT INTO reviews(product_id,user_id,rating,comment,author) SELECT p.id,$2,$3,$4,$5 FROM products p WHERE p.slug=$1 AND EXISTS(SELECT 1 FROM orders o JOIN order_items oi ON oi.order_id=o.id JOIN skus k ON k.id=oi.sku_id WHERE o.user_id=$2 AND o.status='delivered' AND k.product_id=p.id) ON CONFLICT DO NOTHING RETURNING id`, slug, u.ID, rating, comment, author).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "You can review a product once, after it has been delivered to you", http.StatusConflict)
		return
	}
	if err != nil {
		s.logger.Error("save review", "error", err)
		http.Error(w, "Unable to save your review", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/products/"+slug+"#reviews", http.StatusSeeOther)
}

type adminReview struct {
	ID                      int64
	Product, Slug           string
	Rating                  int
	Comment, Author, Status string
	At                      time.Time
}

func (s *Server) adminReviews(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), `SELECT v.id,p.name,p.slug,v.rating,v.comment,v.author,v.status,v.created_at FROM reviews v JOIN products p ON p.id=v.product_id ORDER BY v.status='waiting' DESC,v.id DESC LIMIT 200`)
	var reviews []adminReview
	if err == nil {
		reviews, err = pgx.CollectRows(rows, pgx.RowToStructByPos[adminReview])
	}
	if err != nil {
		s.logger.Error("load reviews", "error", err)
		http.Error(w, "Unable to load reviews", http.StatusInternalServerError)
		return
	}
	s.render(w, "admin_reviews.html", pageData{Title: "Reviews — " + s.cfg().Name + " Admin", User: currentUser(r), Data: reviews})
}

func (s *Server) adminReviewDecide(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r.PathValue("id"))
	status := r.FormValue("status")
	if err != nil || (status != "shown" && status != "hidden") {
		http.Error(w, "Choose show or hide", http.StatusBadRequest)
		return
	}
	if _, err := s.db.Exec(r.Context(), `UPDATE reviews SET status=$2 WHERE id=$1`, id, status); err != nil {
		http.Error(w, "Unable to save", http.StatusInternalServerError)
		return
	}
	s.audit(r, "review."+status, "review", id)
	http.Redirect(w, r, "/admin/reviews", http.StatusSeeOther)
}
