package httpserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var colourPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

type fontPair struct{ Label, Heading, Body string }

var shopFonts = map[string]fontPair{
	"round": {"Rounded and playful", `"Baloo 2"`, `Nunito`},
	"clean": {"Clean and modern", `Figtree`, `Figtree`},
	"book":  {"Storybook", `Lora`, `Lora`},
}

type themePreset struct{ Name, Main, Soft, Pop string }

var themePresets = []themePreset{
	{"Unicorn", "#5b2a9d", "#ffd3e6", "#ffd23f"}, {"Ocean", "#0b4f8a", "#c9ecff", "#ff8a66"},
	{"Jungle", "#14603e", "#daf3cb", "#ffb627"}, {"Berry", "#a3154e", "#ffe0d1", "#5fd6c9"},
}

// shopSetting is one value an administrator can edit. set validates the text
// and applies it to the configuration.
type shopSetting struct {
	key string
	get func(SiteConfig) string
	set func(*SiteConfig, string) error
}

func textSetting(key, label string, minimum, maximum int, field func(*SiteConfig) *string) shopSetting {
	return shopSetting{key: key, get: func(c SiteConfig) string { return *field(&c) }, set: func(c *SiteConfig, v string) error {
		if n := utf8.RuneCountInString(v); n < minimum || n > maximum {
			return fmt.Errorf("%s must be %d to %d characters", label, minimum, maximum)
		}
		*field(c) = v
		return nil
	}}
}

func colourSetting(key string, field func(*SiteConfig) *string) shopSetting {
	return shopSetting{key: key, get: func(c SiteConfig) string { return *field(&c) }, set: func(c *SiteConfig, v string) error {
		if !colourPattern.MatchString(v) {
			return errors.New("choose a valid colour")
		}
		*field(c) = strings.ToLower(v)
		return nil
	}}
}

func linkSetting(key, label string, field func(*SiteConfig) *string) shopSetting {
	return shopSetting{key: key, get: func(c SiteConfig) string { return *field(&c) }, set: func(c *SiteConfig, v string) error {
		if v != "" {
			u, err := url.Parse(v)
			if err != nil || u.Scheme != "https" || u.Host == "" || len(v) > 300 {
				return fmt.Errorf("%s must start with https://", label)
			}
		}
		*field(c) = v
		return nil
	}}
}

func moneySetting(key, label string, field func(*SiteConfig) *int64) shopSetting {
	return shopSetting{key: key, get: func(c SiteConfig) string { return rupees(*field(&c)) }, set: func(c *SiteConfig, v string) error {
		amount, err := parseRupees(v)
		if err != nil {
			return fmt.Errorf("%s must be an amount in rupees", label)
		}
		*field(c) = amount
		return nil
	}}
}

func mediaSetting(key string, field func(*SiteConfig) *int64) shopSetting {
	return shopSetting{key: key, get: func(c SiteConfig) string { return strconv.FormatInt(*field(&c), 10) }, set: func(c *SiteConfig, v string) error {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id < 0 {
			return errors.New("invalid picture")
		}
		*field(c) = id
		return nil
	}}
}

var shopSettings = []shopSetting{
	textSetting("name", "Shop name", 1, 40, func(c *SiteConfig) *string { return &c.Name }),
	textSetting("headline", "Headline", 1, 80, func(c *SiteConfig) *string { return &c.Headline }),
	textSetting("tagline", "Introduction", 1, 240, func(c *SiteConfig) *string { return &c.Tagline }),
	textSetting("business_name", "Business name", 1, 120, func(c *SiteConfig) *string { return &c.BusinessName }),
	textSetting("business_address", "Address", 1, 300, func(c *SiteConfig) *string { return &c.BusinessAddress }),
	textSetting("support_hours", "Opening hours", 1, 120, func(c *SiteConfig) *string { return &c.SupportHours }),
	{key: "support_email", get: func(c SiteConfig) string { return c.SupportEmail }, set: func(c *SiteConfig, v string) error {
		if parsed, err := mail.ParseAddress(v); err != nil || parsed.Address != v {
			return errors.New("enter a valid support email")
		}
		c.SupportEmail = v
		return nil
	}},
	{key: "seller_gstin", get: func(c SiteConfig) string { return c.SellerGSTIN }, set: func(c *SiteConfig, v string) error {
		v = strings.ToUpper(v)
		if v != "" && !validGSTIN(v) {
			return errors.New("that GSTIN does not look right, so check all 15 letters and numbers")
		}
		c.SellerGSTIN = v
		return nil
	}},
	linkSetting("instagram", "Instagram link", func(c *SiteConfig) *string { return &c.Instagram }),
	linkSetting("facebook", "Facebook link", func(c *SiteConfig) *string { return &c.Facebook }),
	colourSetting("main", func(c *SiteConfig) *string { return &c.Main }),
	colourSetting("soft", func(c *SiteConfig) *string { return &c.Soft }),
	colourSetting("pop", func(c *SiteConfig) *string { return &c.Pop }),
	{key: "font", get: func(c SiteConfig) string { return c.Font }, set: func(c *SiteConfig, v string) error {
		if _, ok := shopFonts[v]; !ok {
			return errors.New("choose one of the lettering styles")
		}
		c.Font = v
		return nil
	}},
	moneySetting("free_shipping", "Free delivery amount", func(c *SiteConfig) *int64 { return &c.FreeShippingMinor }),
	moneySetting("flat_shipping", "Delivery charge", func(c *SiteConfig) *int64 { return &c.ShippingFlatMinor }),
	{key: "hold_hours", get: func(c SiteConfig) string {
		return strconv.FormatFloat(c.UnpaidHold.Hours(), 'f', -1, 64)
	}, set: func(c *SiteConfig, v string) error {
		hours, err := strconv.Atoi(v)
		if err != nil || hours < 1 || hours > 720 {
			return errors.New("the unpaid order time must be 1 to 720 whole hours")
		}
		c.UnpaidHold = time.Duration(hours) * time.Hour
		return nil
	}},
	mediaSetting("logo", func(c *SiteConfig) *int64 { return &c.LogoMedia }),
	mediaSetting("hero", func(c *SiteConfig) *int64 { return &c.HeroMedia }),
}

// cfg returns the current shop configuration: startup values with any changes
// saved by an administrator on top.
func (s *Server) cfg() SiteConfig {
	if live := s.live.Load(); live != nil {
		return *live
	}
	return s.site
}

// ReloadSettings reads saved settings. Invalid or unknown rows are skipped so a
// bad value can never stop the shop from starting.
func (s *Server) ReloadSettings(ctx context.Context) error {
	rows, err := s.db.Query(ctx, `SELECT key,value FROM shop_settings`)
	if err != nil {
		return err
	}
	defer rows.Close()
	saved := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return err
		}
		saved[key] = value
	}
	if err := rows.Err(); err != nil {
		return err
	}
	config := s.site
	for _, setting := range shopSettings {
		if value, ok := saved[setting.key]; ok {
			if err := setting.set(&config, value); err != nil {
				s.logger.Warn("ignored saved shop setting", "key", setting.key, "error", err)
			}
		}
	}
	s.live.Store(&config)
	return nil
}

func (s *Server) saveSettings(ctx context.Context, userID int64, values map[string]string) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for key, value := range values {
		if _, err := tx.Exec(ctx, `INSERT INTO shop_settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value,updated_at=now()`, key, value); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,entity_type) VALUES($1,'shop.settings_updated','shop')`, userID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return s.ReloadSettings(ctx)
}

func (s *Server) adminSettingsPage(w http.ResponseWriter, r *http.Request) {
	s.renderSettings(w, r, nil, "")
}

func (s *Server) renderSettings(w http.ResponseWriter, r *http.Request, entered map[string]string, message string) {
	values := map[string]string{}
	for _, setting := range shopSettings {
		values[setting.key] = setting.get(s.cfg())
	}
	for key, value := range entered {
		values[key] = value
	}
	if message != "" {
		w.WriteHeader(http.StatusBadRequest)
	}
	s.render(w, "admin_settings.html", pageData{Title: "Shop look — " + s.cfg().Name + " Admin", User: currentUser(r), Error: message, Data: map[string]any{"Values": values, "Fonts": shopFonts, "Presets": themePresets, "Saved": r.URL.Query().Get("saved") != ""}})
}

func (s *Server) adminSettingsSave(w http.ResponseWriter, r *http.Request) {
	config := s.cfg()
	values := map[string]string{}
	var problems []string
	for _, setting := range shopSettings {
		if setting.key == "logo" || setting.key == "hero" || !r.Form.Has(setting.key) {
			continue
		}
		value := strings.TrimSpace(strings.ReplaceAll(r.FormValue(setting.key), "\r\n", "\n"))
		values[setting.key] = value
		if err := setting.set(&config, value); err != nil {
			problems = append(problems, upperFirst(err.Error())+".")
		}
	}
	if len(problems) > 0 {
		s.renderSettings(w, r, values, strings.Join(problems, " "))
		return
	}
	if preset := r.FormValue("preset"); preset != "" {
		for _, p := range themePresets {
			if p.Name == preset {
				values["main"], values["soft"], values["pop"] = p.Main, p.Soft, p.Pop
			}
		}
	}
	if err := s.saveSettings(r.Context(), currentUser(r).ID, values); err != nil {
		s.logger.Error("save shop settings", "error", err)
		http.Error(w, "Unable to save settings", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/settings?saved=1", http.StatusSeeOther)
}

func (s *Server) adminSettingsImage(w http.ResponseWriter, r *http.Request) {
	slot := r.PathValue("slot")
	if slot != "logo" && slot != "hero" {
		http.NotFound(w, r)
		return
	}
	id := int64(0)
	if r.FormValue("remove") == "" {
		var ok bool
		if id, ok = s.receiveImage(w, r); !ok {
			return
		}
	}
	if err := s.saveSettings(r.Context(), currentUser(r).ID, map[string]string{slot: strconv.FormatInt(id, 10)}); err != nil {
		http.Error(w, "Unable to save picture", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/settings?saved=1", http.StatusSeeOther)
}

// themeCSS serves the colours and lettering as a stylesheet, because the
// content security policy blocks inline styles.
func (s *Server) themeCSS(w http.ResponseWriter, _ *http.Request) {
	c := s.cfg()
	font, ok := shopFonts[c.Font]
	if !ok {
		font = shopFonts["round"]
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	fmt.Fprintf(w, `:root{--main:%s;--onmain:%s;--soft:%s;--onsoft:%s;--pop:%s;--onpop:%s;--head:%s,system-ui,sans-serif;--body:%s,system-ui,sans-serif}`,
		c.Main, textOn(c.Main), c.Soft, textOn(c.Soft), c.Pop, textOn(c.Pop), font.Heading, font.Body)
}

// textOn picks the text colour with the better contrast on a background.
func textOn(background string) string {
	const dark, white = "#24143f", "#ffffff"
	if !colourPattern.MatchString(background) {
		return dark
	}
	light := luminance(background)
	if (1.05)/(light+0.05) > (light+0.05)/(luminance(dark)+0.05) {
		return white
	}
	return dark
}

func luminance(colour string) float64 {
	channel := func(i int) float64 {
		v, _ := strconv.ParseUint(colour[i:i+2], 16, 8)
		c := float64(v) / 255
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(1) + 0.7152*channel(3) + 0.0722*channel(5)
}

var rupeePattern = regexp.MustCompile(`^([0-9]{1,8})(?:\.([0-9]{1,2}))?$`)

func parseRupees(v string) (int64, error) {
	m := rupeePattern.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return 0, errors.New("invalid amount")
	}
	whole, _ := strconv.ParseInt(m[1], 10, 64)
	paise, _ := strconv.ParseInt((m[2] + "00")[:2], 10, 64)
	return whole*100 + paise, nil
}

func rupees(minor int64) string {
	if minor%100 == 0 {
		return strconv.FormatInt(minor/100, 10)
	}
	return fmt.Sprintf("%d.%02d", minor/100, minor%100)
}

func formatMoney(minor int64) string {
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	digits := strconv.FormatInt(minor/100, 10)
	// Indian grouping: the last three digits, then pairs.
	if len(digits) > 3 {
		head, tail := digits[:len(digits)-3], digits[len(digits)-3:]
		var groups []string
		for len(head) > 2 {
			groups = append([]string{head[len(head)-2:]}, groups...)
			head = head[:len(head)-2]
		}
		digits = strings.Join(append(append([]string{head}, groups...), tail), ",")
	}
	return fmt.Sprintf("%s₹%s.%02d", sign, digits, minor%100)
}

func upperFirst(v string) string {
	r, size := utf8.DecodeRuneInString(v)
	return strings.ToUpper(string(r)) + v[size:]
}
