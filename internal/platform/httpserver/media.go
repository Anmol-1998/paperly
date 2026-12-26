package httpserver

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"github.com/jackc/pgx/v5"
)

const (
	maxUploadBytes = 8 << 20
	maxImageSide   = 1600
	maxImagePixels = 50_000_000
)

var errImage = errors.New("choose a JPG or PNG photo up to 8 MB")

// cleanImage decodes an uploaded photo, turns it the right way up, shrinks it
// and encodes it again. Encoding again drops hidden data such as the place where
// a phone photo was taken.
func cleanImage(raw []byte) ([]byte, string, error) {
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png") || config.Width < 1 || config.Height < 1 || config.Width*config.Height > maxImagePixels {
		return nil, "", errImage
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", errImage
	}
	picture := shrink(decoded, maxImageSide)
	var out bytes.Buffer
	if format == "png" {
		if err := png.Encode(&out, picture); err != nil {
			return nil, "", err
		}
		return out.Bytes(), "image/png", nil
	}
	picture = turn(picture, jpegOrientation(raw))
	if err := jpeg.Encode(&out, picture, &jpeg.Options{Quality: 86}); err != nil {
		return nil, "", err
	}
	return out.Bytes(), "image/jpeg", nil
}

// shrink averages the source pixels behind each output pixel.
func shrink(src image.Image, side int) *image.NRGBA {
	b := src.Bounds()
	full := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(full, full.Bounds(), src, b.Min, draw.Src)
	longest := max(b.Dx(), b.Dy())
	if longest <= side {
		return full
	}
	w, h := max(1, b.Dx()*side/longest), max(1, b.Dy()*side/longest)
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0, y1 := y*b.Dy()/h, max((y+1)*b.Dy()/h, y*b.Dy()/h+1)
		for x := range w {
			x0, x1 := x*b.Dx()/w, max((x+1)*b.Dx()/w, x*b.Dx()/w+1)
			var red, green, blue, alpha, count uint64
			for sy := y0; sy < y1; sy++ {
				row := full.Pix[sy*full.Stride:]
				for sx := x0; sx < x1; sx++ {
					p := row[sx*4 : sx*4+4]
					a := uint64(p[3])
					red, green, blue = red+uint64(p[0])*a, green+uint64(p[1])*a, blue+uint64(p[2])*a
					alpha += a
					count++
				}
			}
			o := out.Pix[y*out.Stride+x*4:]
			if alpha > 0 {
				o[0], o[1], o[2] = uint8(red/alpha), uint8(green/alpha), uint8(blue/alpha)
			}
			o[3] = uint8(alpha / count)
		}
	}
	return out
}

func turn(src *image.NRGBA, orientation int) *image.NRGBA {
	if orientation < 2 || orientation > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	outW, outH := w, h
	if orientation >= 5 {
		outW, outH = h, w
	}
	out := image.NewNRGBA(image.Rect(0, 0, outW, outH))
	for y := range h {
		for x := range w {
			var dx, dy int
			switch orientation {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			copy(out.Pix[dy*out.Stride+dx*4:], src.Pix[y*src.Stride+x*4:y*src.Stride+x*4+4])
		}
	}
	return out
}

// jpegOrientation reads the EXIF orientation tag, or returns 1.
func jpegOrientation(raw []byte) int {
	for i := 2; i+4 <= len(raw) && raw[i] == 0xFF; {
		marker, size := raw[i+1], int(binary.BigEndian.Uint16(raw[i+2:]))
		if marker == 0xDA || size < 2 || i+2+size > len(raw) {
			return 1
		}
		segment := raw[i+4 : i+2+size]
		i += 2 + size
		if marker != 0xE1 || len(segment) < 14 || string(segment[:6]) != "Exif\x00\x00" {
			continue
		}
		tiff := segment[6:]
		var order binary.ByteOrder = binary.BigEndian
		if string(tiff[:2]) == "II" {
			order = binary.LittleEndian
		}
		at := int(order.Uint32(tiff[4:]))
		if at < 8 || at+2 > len(tiff) {
			return 1
		}
		for n := int(order.Uint16(tiff[at:])); n > 0; n-- {
			entry := at + 2 + (n-1)*12
			if entry+12 <= len(tiff) && order.Uint16(tiff[entry:]) == 0x0112 {
				return int(order.Uint16(tiff[entry+8:]))
			}
		}
		return 1
	}
	return 1
}

// receiveImage stores the uploaded "image" file and returns its id. It writes
// an error response and returns false when there is no usable picture.
func (s *Server) receiveImage(w http.ResponseWriter, r *http.Request) (int64, bool) {
	file, _, err := r.FormFile("image")
	if err != nil {
		http.Error(w, upperFirst(errImage.Error()), http.StatusBadRequest)
		return 0, false
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxUploadBytes+1))
	if err != nil || len(raw) > maxUploadBytes {
		http.Error(w, upperFirst(errImage.Error()), http.StatusBadRequest)
		return 0, false
	}
	content, contentType, err := cleanImage(raw)
	if err != nil {
		http.Error(w, upperFirst(errImage.Error()), http.StatusBadRequest)
		return 0, false
	}
	var id int64
	if err := s.db.QueryRow(r.Context(), `INSERT INTO media(content_type,content,created_by) VALUES($1,$2,$3) RETURNING id`, contentType, content, currentUser(r).ID).Scan(&id); err != nil {
		s.logger.Error("save picture", "error", err)
		http.Error(w, "Unable to save picture", http.StatusInternalServerError)
		return 0, false
	}
	return id, true
}

func (s *Server) mediaFile(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var content []byte
	var contentType string
	err = s.db.QueryRow(r.Context(), `SELECT content_type,content FROM media WHERE id=$1`, id).Scan(&contentType, &content)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Unable to load picture", http.StatusInternalServerError)
		return
	}
	// A picture never changes under the same id.
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(content)))
	_, _ = w.Write(content)
}

func (s *Server) adminProductImage(w http.ResponseWriter, r *http.Request) {
	productID, err := parseID(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var mediaID *int64
	if r.FormValue("remove") == "" {
		id, ok := s.receiveImage(w, r)
		if !ok {
			return
		}
		mediaID = &id
	}
	tag, err := s.db.Exec(r.Context(), `UPDATE products SET image_media_id=$2,updated_at=now() WHERE id=$1`, productID, mediaID)
	if err != nil || tag.RowsAffected() != 1 {
		http.Error(w, "Unable to save picture", http.StatusInternalServerError)
		return
	}
	s.audit(r, "product.image_updated", "product", productID)
	http.Redirect(w, r, "/admin/products/"+r.PathValue("id")+"?saved=1", http.StatusSeeOther)
}

// categoryImage returns the bundled picture for a category, or a general one.
func categoryImage(slug string) string {
	for _, extension := range []string{".png", ".svg"} {
		name := "category-" + slug + extension
		if _, err := os.Stat(filepath.Join("web/static/images/products", name)); err == nil {
			return name
		}
	}
	return "placeholder.svg"
}
