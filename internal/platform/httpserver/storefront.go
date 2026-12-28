package httpserver

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

type ProductCard struct {
	ID                                 int64
	Name, Slug, Brand, Category, Image string
	Price                              int64
	Available                          int
	Wholesale                          int64
}
type HomeData struct {
	Products        []ProductCard
	Categories      []string
	Query, Category string
	Page            int
	HasPrevious     bool
	HasNext         bool
	PreviousURL     string
	NextURL         string
}
type SKUView struct {
	ID         int64
	Code, Name string
	Price      int64
	Available  int
	OnHand     int
	Wholesale  Wholesale
	Hidden     bool
}
type ProductView struct {
	ProductCard
	Description    string
	Personalisable bool
	SKUs           []SKUView
	Reviews        ProductReviews
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	category := strings.TrimSpace(r.URL.Query().Get("category"))
	page, err := cataloguePage(r.URL.Query().Get("page"))
	if err != nil {
		http.Error(w, "Invalid catalogue page", http.StatusBadRequest)
		return
	}
	const limit = 24
	offset := (page - 1) * limit
	rows, err := s.db.Query(r.Context(), `SELECT p.id,p.name,p.slug,b.name,c.name,COALESCE('/media/'||p.image_media_id,'/static/images/products/'||p.primary_image_filename),COALESCE(MIN(sp.amount_minor),0),COALESCE(SUM(GREATEST(i.on_hand-i.reserved,0)),0)::int,COALESCE(MIN(sw.amount_minor),0) FROM products p JOIN brands b ON b.id=p.brand_id JOIN categories c ON c.id=p.category_id JOIN skus s ON s.product_id=p.id AND s.status='active' JOIN sku_prices sp ON sp.sku_id=s.id AND sp.valid_until IS NULL LEFT JOIN inventory_stock i ON i.sku_id=s.id LEFT JOIN sku_wholesale sw ON sw.sku_id=s.id WHERE p.status='published' AND ($1='' OR p.name ILIKE '%%'||$1||'%%' OR b.name ILIKE '%%'||$1||'%%') AND ($2='' OR c.slug=$2) GROUP BY p.id,b.name,c.name ORDER BY p.published_at DESC,p.id DESC LIMIT $3 OFFSET $4`, q, category, limit+1, offset)
	if err != nil {
		s.logger.Error("catalog query", "error", err)
		http.Error(w, "Unable to load the shop", 500)
		return
	}
	defer rows.Close()
	data := HomeData{Query: q, Category: category, Page: page, HasPrevious: page > 1}
	for rows.Next() {
		var p ProductCard
		if err := rows.Scan(&p.ID, &p.Name, &p.Slug, &p.Brand, &p.Category, &p.Image, &p.Price, &p.Available, &p.Wholesale); err != nil {
			http.Error(w, "Unable to load the shop", http.StatusInternalServerError)
			return
		}
		data.Products = append(data.Products, p)
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "Unable to load the shop", http.StatusInternalServerError)
		return
	}
	if len(data.Products) > limit {
		data.Products = data.Products[:limit]
		data.HasNext = true
	}
	if data.HasPrevious {
		data.PreviousURL = cataloguePageURL(q, category, page-1)
	}
	if data.HasNext {
		data.NextURL = cataloguePageURL(q, category, page+1)
	}
	crows, err := s.db.Query(r.Context(), `SELECT name,slug FROM categories WHERE is_active ORDER BY name`)
	if err != nil {
		http.Error(w, "Unable to load categories", http.StatusInternalServerError)
		return
	}
	defer crows.Close()
	for crows.Next() {
		var name, slug string
		if err := crows.Scan(&name, &slug); err != nil {
			http.Error(w, "Unable to load categories", http.StatusInternalServerError)
			return
		}
		data.Categories = append(data.Categories, slug+"|"+name)
	}
	if err := crows.Err(); err != nil {
		http.Error(w, "Unable to load categories", http.StatusInternalServerError)
		return
	}
	s.render(w, "home.html", pageData{Title: s.cfg().Name + " — thoughtful stationery", Description: s.cfg().Description, User: currentUser(r), Data: data})
}

func cataloguePage(raw string) (int, error) {
	if raw == "" {
		return 1, nil
	}
	page, err := strconv.Atoi(raw)
	if err != nil || page < 1 || page > 10000 {
		return 0, strconv.ErrSyntax
	}
	return page, nil
}

func cataloguePageURL(query, category string, page int) string {
	values := url.Values{}
	if query != "" {
		values.Set("q", query)
	}
	if category != "" {
		values.Set("category", category)
	}
	if page > 1 {
		values.Set("page", strconv.Itoa(page))
	}
	if encoded := values.Encode(); encoded != "" {
		return "/?" + encoded
	}
	return "/"
}

func (s *Server) productDetail(w http.ResponseWriter, r *http.Request) {
	var p ProductView
	err := s.db.QueryRow(r.Context(), `SELECT p.id,p.name,p.slug,b.name,c.name,COALESCE('/media/'||p.image_media_id,'/static/images/products/'||p.primary_image_filename),p.description,p.personalisable FROM products p JOIN brands b ON b.id=p.brand_id JOIN categories c ON c.id=p.category_id WHERE p.slug=$1 AND p.status='published'`, r.PathValue("slug")).Scan(&p.ID, &p.Name, &p.Slug, &p.Brand, &p.Category, &p.Image, &p.Description, &p.Personalisable)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Unable to load product", http.StatusInternalServerError)
		return
	}
	rows, err := s.db.Query(r.Context(), `SELECT s.id,s.sku_code,s.display_name,sp.amount_minor,COALESCE(i.on_hand-i.reserved,0)::int,COALESCE(sw.amount_minor,0),COALESCE(sw.min_quantity,0) FROM skus s JOIN sku_prices sp ON sp.sku_id=s.id AND sp.valid_until IS NULL LEFT JOIN inventory_stock i ON i.sku_id=s.id LEFT JOIN sku_wholesale sw ON sw.sku_id=s.id WHERE s.product_id=$1 AND s.status='active' ORDER BY s.display_name`, p.ID)
	if err != nil {
		http.Error(w, "Unable to load product", 500)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var v SKUView
		if err := rows.Scan(&v.ID, &v.Code, &v.Name, &v.Price, &v.Available, &v.Wholesale.Price, &v.Wholesale.From); err != nil {
			http.Error(w, "Unable to load product", http.StatusInternalServerError)
			return
		}
		p.SKUs = append(p.SKUs, v)
		if p.Price == 0 || v.Price < p.Price {
			p.Price = v.Price
		}
		p.Available += v.Available
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "Unable to load product", http.StatusInternalServerError)
		return
	}
	if p.Reviews, err = s.productReviews(r.Context(), p.ID, currentUser(r)); err != nil {
		s.logger.Error("load reviews", "error", err)
		http.Error(w, "Unable to load product", http.StatusInternalServerError)
		return
	}
	s.render(w, "product.html", pageData{Title: p.Name + " — " + s.cfg().Name, Description: p.Description, User: currentUser(r), Data: p})
}

func intField(r *http.Request, name string, min, max int) (int, bool) {
	v, err := strconv.Atoi(r.FormValue(name))
	return v, err == nil && v >= min && v <= max
}
