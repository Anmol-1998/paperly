package httpserver

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Mailer sends messages through any SMTP provider.
type Mailer struct{ Host, Port, Username, Password, From string }

func (m Mailer) enabled() bool { return m.Host != "" }

func (m Mailer) send(ctx context.Context, shop, to, subject, body string) error {
	address := net.JoinHostPort(m.Host, m.Port)
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	secure := &tls.Config{ServerName: m.Host, MinVersion: tls.VersionTLS12}
	if m.Port == "465" {
		conn = tls.Client(conn, secure)
	}
	client, err := smtp.NewClient(conn, m.Host)
	if err != nil {
		return err
	}
	defer client.Close()
	if m.Port != "465" {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(secure); err != nil {
				return err
			}
		} else if ip := net.ParseIP(m.Host); m.Host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return errors.New("the mail server does not offer an encrypted connection")
		}
	}
	if m.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", m.Username, m.Password, m.Host)); err != nil {
			return err
		}
	}
	if err := client.Mail(m.From); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(message(m.From, shop, to, subject, body, time.Now())); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	// The message is accepted once Close succeeds, so a failed goodbye is fine.
	_ = client.Quit()
	return nil
}

func message(from, shop, to, subject, body string, at time.Time) []byte {
	clean := strings.NewReplacer("\r", " ", "\n", " ")
	var out bytes.Buffer
	sender, recipient := mail.Address{Name: clean.Replace(shop), Address: from}, mail.Address{Address: to}
	domain := from[strings.LastIndex(from, "@")+1:]
	fmt.Fprintf(&out, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n",
		sender.String(), recipient.String(), mime.QEncoding.Encode("utf-8", clean.Replace(subject)), at.Format(time.RFC1123Z), randomHex(16), domain)
	encoded := base64.StdEncoding.EncodeToString([]byte(body))
	for len(encoded) > 76 {
		out.WriteString(encoded[:76] + "\r\n")
		encoded = encoded[76:]
	}
	out.WriteString(encoded + "\r\n")
	return out.Bytes()
}

type execer interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func (s *Server) queueEmail(ctx context.Context, db execer, to, subject, body string) error {
	if !s.mailer.enabled() {
		return nil
	}
	_, err := db.Exec(ctx, `INSERT INTO outbox_emails(recipient,subject,body) VALUES($1,$2,$3)`, to, subject, body+"\n\n"+s.cfg().Name+"\n"+s.cfg().StoreURL+"\n")
	return err
}

// orderEmails maps an order event to the subject and text the customer receives.
// The text can use the order total.
var orderEmails = map[string][2]string{
	"order.placed":                {"We have your order", "Thank you! Your items are set aside. The total is %s. Please pay online, or ask for cash on delivery, to confirm the order."},
	"order.cod_approved":          {"Cash on delivery approved", "You can pay %s in cash when your parcel arrives. We will start packing soon."},
	"order.cod_declined":          {"Please pay online", "We cannot offer cash on delivery for this order. You can still pay %s online to confirm it."},
	"order.paid_online":           {"Payment received", "We received your payment of %s. We will start packing soon."},
	"order.shipped":               {"Your order is on its way", "Your parcel has been sent. The order total is %s."},
	"order.delivered":             {"Your order was delivered", "We hope you love it. The order total was %s. Tell us how we did on our feedback page."},
	"order.cancelled":             {"Your order was cancelled", "This order for %s is cancelled."},
	"order.cancelled_by_customer": {"Your order was cancelled", "As you asked, this order for %s is cancelled."},
	"order.expired_unpaid":        {"Your order was cancelled", "We did not receive payment of %s in time, so this order is cancelled. You are welcome to order again."},
	"order.refunded_online":       {"Your refund is on its way", "We have refunded %s to the way you paid. Your bank may take a few days to show it."},
	"order.counter_sale":          {"Thank you for shopping with us", "You paid %s in our shop."},
	"order.delivery_updated":      {"Delivery details changed", "We changed the delivery details of this order for %s. Please check them, and tell us if anything is wrong."},
	"order.cash_refunded":         {"Your refund", "We have recorded a cash refund of %s."},
}

// emailOrder queues the message for an order event, if there is one.
func (s *Server) emailOrder(ctx context.Context, tx pgx.Tx, orderID int64, event string) error {
	text, ok := orderEmails[event]
	if !s.mailer.enabled() || (!ok && event != "order.cod_requested") {
		return nil
	}
	var to, name, number, tracking, guestKey string
	var total int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(NULLIF(o.contact_email,''),u.email::text),o.shipping_name,o.order_number,o.total_minor,o.courier_tracking,o.guest_key FROM orders o JOIN users u ON u.id=o.user_id WHERE o.id=$1`, orderID).Scan(&to, &name, &number, &total, &tracking, &guestKey); err != nil {
		return err
	}
	if to == counterEmail {
		return nil
	}
	c := s.cfg()
	if event == "order.cod_requested" {
		return s.queueEmail(ctx, tx, c.SupportEmail, "Cash on delivery request: "+number, fmt.Sprintf("%s is asking to pay %s in cash on delivery.\n\nDecide here: %s/admin/orders/%s", name, formatMoney(total), c.StoreURL, number))
	}
	body := "Hello " + name + ",\n\n" + fmt.Sprintf(text[1], formatMoney(total))
	if event == "order.shipped" && tracking != "" {
		body += "\n\nTracking: " + tracking
	}
	link := c.StoreURL + "/orders/" + number
	if guestKey != "" {
		// A guest cannot sign in, so the link itself opens the order.
		link += "/open?key=" + guestKey
	}
	return s.queueEmail(ctx, tx, to, text[0]+": "+number, body+"\n\nSee your order: "+link)
}

// SendQueuedEmails sends every message that is due. Several copies of the app
// can run this at once. A message that fails is tried again, a little later each
// time, up to eight times.
func (s *Server) SendQueuedEmails(ctx context.Context) error {
	for s.mailer.enabled() {
		var id int64
		var to, subject, body string
		err := s.db.QueryRow(ctx, `UPDATE outbox_emails SET attempts=attempts+1,next_attempt_at=now()+make_interval(mins=>(2^attempts)::int) WHERE id=(SELECT id FROM outbox_emails WHERE sent_at IS NULL AND attempts<8 AND next_attempt_at<=now() ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING id,recipient,subject,body`).Scan(&id, &to, &subject, &body)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.mailer.send(ctx, s.cfg().Name, to, subject, body); err != nil {
			s.logger.Warn("email not sent, will retry", "id", id, "error", err)
			if _, err := s.db.Exec(ctx, `UPDATE outbox_emails SET last_error=$2 WHERE id=$1`, id, err.Error()); err != nil {
				return err
			}
			continue
		}
		// The text is cleared because it can hold a password reset link.
		if _, err := s.db.Exec(ctx, `UPDATE outbox_emails SET sent_at=now(),body='',last_error='' WHERE id=$1`, id); err != nil {
			return err
		}
	}
	return nil
}
