package httpserver

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestMoney(t *testing.T) {
	for text, want := range map[string]int64{"349": 34900, "349.5": 34950, "0.05": 5, " 12.34 ": 1234} {
		if got, err := parseRupees(text); err != nil || got != want {
			t.Errorf("parseRupees(%q) = %d, %v", text, got, err)
		}
	}
	for _, text := range []string{"", "-1", "1.234", "1e5", "₹5", "999999999"} {
		if _, err := parseRupees(text); err == nil {
			t.Errorf("parseRupees(%q) was accepted", text)
		}
	}
	for minor, want := range map[int64]string{5: "₹0.05", 99900: "₹999.00", 12345678: "₹1,23,456.78", 1000000000: "₹1,00,00,000.00", -5000: "-₹50.00"} {
		if got := formatMoney(minor); got != want {
			t.Errorf("formatMoney(%d) = %q, want %q", minor, got, want)
		}
	}
}

func TestTextStaysReadableOnThemeColours(t *testing.T) {
	for _, p := range themePresets {
		for _, c := range []string{p.Main, p.Soft, p.Pop} {
			a, b := luminance(c), luminance(textOn(c))
			if ratio := (max(a, b) + 0.05) / (min(a, b) + 0.05); ratio < 4.5 {
				t.Errorf("%s: contrast on %s is %.1f", p.Name, c, ratio)
			}
		}
	}
}

func TestCleanImageTurnsShrinksAndRemovesHiddenData(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 2000, 1000))
	for y := range 1000 {
		for x := range 2000 {
			src.Set(x, y, color.RGBA{uint8(255 * (x / 1000)), 0, 200, 255})
		}
	}
	var plain bytes.Buffer
	if err := jpeg.Encode(&plain, src, nil); err != nil {
		t.Fatal(err)
	}
	exif := append([]byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01"), 0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, 6, 0, 0, 0, 0, 0, 0)
	exif = append(exif, "SECRET-GPS"...)
	raw := append([]byte{0xFF, 0xD8, 0xFF, 0xE1}, binary.BigEndian.AppendUint16(nil, uint16(len(exif)+2))...)
	raw = append(append(raw, exif...), plain.Bytes()[2:]...)
	out, contentType, err := cleanImage(raw)
	if err != nil || contentType != "image/jpeg" {
		t.Fatal(contentType, err)
	}
	if bytes.Contains(out, []byte("SECRET-GPS")) {
		t.Error("hidden data was kept")
	}
	got, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil || got.Bounds().Dx() != 800 || got.Bounds().Dy() != 1600 {
		t.Fatalf("size = %v, %v", got.Bounds(), err)
	}
	// Orientation 6 moves the left (not red) half of the source to the top.
	if red, _, _, _ := got.At(400, 100).RGBA(); red > 0x4000 {
		t.Error("photo was turned the wrong way")
	}
	for _, bad := range [][]byte{nil, []byte("<svg onload=alert(1)>"), []byte("GIF89a"), plain.Bytes()[:200]} {
		if _, _, err := cleanImage(bad); err == nil {
			t.Error("accepted a bad picture")
		}
	}
}

func TestSettingsAreValidatedSavedAndReloaded(t *testing.T) {
	server, pool, fixture := newCommerceIntegrationFixture(t, 1)
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM shop_settings`) })
	ctx := context.Background()
	if err := server.saveSettings(ctx, fixture.userID, map[string]string{"name": "Test Shop", "main": "red;}", "hold_hours": "48"}); err != nil {
		t.Fatal(err)
	}
	if c := server.cfg(); c.Name != "Test Shop" || c.Main != DefaultSiteConfig().Main || c.HoldText() != "48 hours" {
		t.Fatalf("config = %+v", c)
	}
	for _, setting := range shopSettings {
		var bad string
		switch setting.key {
		case "instagram", "facebook":
			bad = "javascript:alert(1)"
		default:
			bad = strings.Repeat("x", 500)
		}
		c := server.cfg()
		if setting.set(&c, bad) == nil {
			t.Errorf("%s accepted %.20q", setting.key, bad)
		}
	}
}

func TestPrintedNamesShareStock(t *testing.T) {
	server, pool, fixture := newCommerceIntegrationFixture(t, 3)
	add := func(name, quantity string, want int) {
		t.Helper()
		got := serveAsUser(server.addCartItem, fixture.userID, http.MethodPost, "/", url.Values{"sku_id": {itoa(fixture.skuID)}, "quantity": {quantity}, "print_name": {name}}, "")
		if got.Code != want {
			t.Fatalf("add %q x%s = %d, want %d: %s", name, quantity, got.Code, want, got.Body)
		}
	}
	add("Asha", "1", http.StatusBadRequest)
	if _, err := pool.Exec(context.Background(), `UPDATE products SET personalisable=true WHERE id=(SELECT product_id FROM skus WHERE id=$1)`, fixture.skuID); err != nil {
		t.Fatal(err)
	}
	add("Asha", "1", done)
	add("आशा", "1", done)
	add("Asha", "2", conflict)
	add("NameIsTooLong", "1", http.StatusBadRequest)
	add("", "1", done)
	placed := serveAsUser(server.checkout, fixture.userID, http.MethodPost, "/checkout", url.Values{"shipping_name": {"Test Customer"}, "shipping_phone": {"+91 98765 43210"}, "shipping_address": {"42 Integration Test Road"}, "idempotency_key": {"printed-names-key"}}, "")
	if placed.Code != done {
		t.Fatalf("checkout = %d: %s", placed.Code, placed.Body)
	}
	var names string
	var reserved int
	if err := pool.QueryRow(context.Background(), `SELECT string_agg(print_name,',' ORDER BY print_name COLLATE "C"),(SELECT reserved FROM inventory_stock WHERE sku_id=$1) FROM order_items WHERE sku_id=$1`, fixture.skuID).Scan(&names, &reserved); err != nil {
		t.Fatal(err)
	}
	if names != ",Asha,आशा" || reserved != 3 {
		t.Fatalf("names=%q reserved=%d", names, reserved)
	}
}
