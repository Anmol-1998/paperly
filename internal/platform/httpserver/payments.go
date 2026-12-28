package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// payPage creates the payment at the provider, once per order, and opens its
// checkout form.
func (s *Server) payPage(w http.ResponseWriter, r *http.Request) {
	if !s.payments.enabled() {
		http.Error(w, "Online payment is not switched on yet", http.StatusConflict)
		return
	}
	ctx, number := r.Context(), r.PathValue("number")
	fail := func(err error) {
		s.logger.Error("start payment", "order", number, "error", err)
		http.Error(w, "Payment is not available right now. Your order is saved, so please try again.", http.StatusBadGateway)
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		fail(err)
		return
	}
	defer tx.Rollback(ctx)
	order, err := lockOrder(ctx, tx, number, currentUser(r).ID)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(err)
		return
	}
	if !order.CanPay() {
		http.Redirect(w, r, "/orders/"+number, http.StatusSeeOther)
		return
	}
	var total int64
	var providerOrder, phone string
	if err := tx.QueryRow(ctx, `SELECT total_minor,COALESCE(provider_order_id,''),shipping_phone FROM orders WHERE id=$1`, order.ID).Scan(&total, &providerOrder, &phone); err != nil {
		fail(err)
		return
	}
	if providerOrder == "" {
		if providerOrder, err = s.payments.createOrder(ctx, number, total); err != nil {
			fail(err)
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE orders SET provider_order_id=$2,payment_checked_at=now(),updated_at=now() WHERE id=$1`, order.ID, providerOrder); err != nil {
			fail(err)
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		fail(err)
		return
	}
	// Only this page may load the provider's checkout form.
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: https://*.razorpay.com; style-src 'self' 'unsafe-inline'; script-src 'self' https://checkout.razorpay.com https://cdn.razorpay.com; connect-src 'self' https://*.razorpay.com; frame-src https://*.razorpay.com; base-uri 'self'; form-action 'self' https://*.razorpay.com; frame-ancestors 'none'")
	s.render(w, "pay.html", pageData{Title: "Pay for order " + number, User: currentUser(r), Data: map[string]any{"Number": number, "Total": total, "ProviderOrder": providerOrder, "Key": s.payments.KeyID, "Phone": phone, "TestMode": s.payments.TestMode()}})
}

// payReturn handles the browser coming back from checkout. The payment is looked
// up at the provider, so nothing the browser sends is trusted by itself.
func (s *Server) payReturn(w http.ResponseWriter, r *http.Request) {
	number := r.PathValue("number")
	paymentID, providerOrder := r.FormValue("razorpay_payment_id"), r.FormValue("razorpay_order_id")
	if !validSignature(s.payments.KeySecret, []byte(providerOrder+"|"+paymentID), r.FormValue("razorpay_signature")) {
		http.Error(w, "This payment could not be checked. If you were charged, your order will update by itself.", http.StatusBadRequest)
		return
	}
	payment, err := s.payments.payment(r.Context(), paymentID)
	if err == nil && payment.OrderID == providerOrder {
		_, err = s.recordPayment(r.Context(), payment)
	}
	if err != nil {
		// The provider's own message to the webhook will still settle the order.
		s.logger.Error("confirm payment", "order", number, "payment", paymentID, "error", err)
	}
	http.Redirect(w, r, "/orders/"+number+"?paying=1", http.StatusSeeOther)
}

// paymentWebhook receives signed events from the provider. Events can arrive
// twice, late or out of order, and all of those are safe here.
func (s *Server) paymentWebhook(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Unreadable event", http.StatusBadRequest)
		return
	}
	if !validSignature(s.payments.WebhookSecret, raw, r.Header.Get("X-Razorpay-Signature")) {
		http.Error(w, "Invalid signature", http.StatusUnauthorized)
		return
	}
	var event struct {
		Event   string `json:"event"`
		Payload struct {
			Payment struct{ Entity razorpayPayment } `json:"payment"`
			Refund  struct{ Entity razorpayRefund }  `json:"refund"`
		} `json:"payload"`
	}
	eventID := r.Header.Get("X-Razorpay-Event-Id")
	if err := json.Unmarshal(raw, &event); err != nil || eventID == "" || event.Event == "" {
		http.Error(w, "Unreadable event", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	var seen bool
	err = s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM payment_events WHERE provider='razorpay' AND provider_event_id=$1)`, eventID).Scan(&seen)
	var orderID *int64
	if err == nil && !seen {
		switch event.Event {
		case "payment.captured", "order.paid":
			orderID, err = s.recordPayment(ctx, event.Payload.Payment.Entity)
		case "payment.failed":
			orderID, err = s.recordFailedPayment(ctx, event.Payload.Payment.Entity)
		case "refund.processed":
			orderID, err = s.recordRefund(ctx, event.Payload.Refund.Entity)
		}
		if err == nil {
			// Stored last: if anything above failed, the provider sends it again.
			// Only the ids are kept, not the customer's payment details.
			_, err = s.db.Exec(ctx, `INSERT INTO payment_events(provider,provider_event_id,event_type,order_id,payload) VALUES('razorpay',$1,$2,$3,jsonb_build_object('payment_id',$4::text,'refund_id',$5::text)) ON CONFLICT DO NOTHING`, eventID, event.Event, orderID, event.Payload.Payment.Entity.ID, event.Payload.Refund.Entity.ID)
		}
	}
	if err != nil {
		s.logger.Error("payment event", "event", event.Event, "id", eventID, "error", err)
		http.Error(w, "Try again", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// recordPayment marks an order paid. A payment for an unknown order, or with the
// wrong amount, is logged for a person to look at and never marks an order paid.
func (s *Server) recordPayment(ctx context.Context, payment razorpayPayment) (*int64, error) {
	if payment.Status != "captured" || payment.OrderID == "" || payment.ID == "" {
		return nil, nil
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var id, total int64
	var status, state, existing string
	err = tx.QueryRow(ctx, `SELECT id,total_minor,status,payment_status,COALESCE(provider_payment_id,'') FROM orders WHERE provider_order_id=$1 FOR UPDATE`, payment.OrderID).Scan(&id, &total, &status, &state, &existing)
	if errors.Is(err, pgx.ErrNoRows) {
		s.logger.Warn("payment for an unknown order", "payment", payment.ID)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if payment.Amount != total || payment.Currency != "INR" {
		s.logger.Error("payment amount does not match the order", "order_id", id, "payment", payment.ID, "amount", payment.Amount, "currency", payment.Currency, "expected", total)
		return &id, nil
	}
	if state == "paid" || state == "refunded" {
		if existing != payment.ID {
			s.logger.Error("order was paid twice and one payment needs a refund", "order_id", id, "payment", payment.ID)
		}
		return &id, nil
	}
	// A late payment on a cancelled order is recorded without reopening the
	// order, so an administrator sees that a refund is due.
	if _, err := tx.Exec(ctx, `UPDATE orders SET payment_status='paid',payment_method='online',cod_request=CASE WHEN cod_request='approved' THEN 'none' ELSE cod_request END,provider_payment_id=$2,updated_at=now() WHERE id=$1`, id, payment.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(action,entity_type,entity_id) VALUES('order.paid_online','order',$1)`, id); err != nil {
		return nil, err
	}
	if err := s.emailOrder(ctx, tx, id, "order.paid_online"); err != nil {
		return nil, err
	}
	return &id, tx.Commit(ctx)
}

func (s *Server) recordFailedPayment(ctx context.Context, payment razorpayPayment) (*int64, error) {
	var id int64
	err := s.db.QueryRow(ctx, `WITH changed AS (UPDATE orders SET payment_status='failed',updated_at=now() WHERE provider_order_id=$1 AND payment_status='pending' AND payment_method='online' RETURNING id), noted AS (INSERT INTO audit_events(action,entity_type,entity_id) SELECT 'order.payment_failed','order',id FROM changed) SELECT id FROM changed`, payment.OrderID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &id, err
}

// CheckPayments asks the provider about orders that still look unpaid, in case a
// payment was made and the message about it never arrived. An order is asked about
// every five minutes at first and less often as it gets older, up to every six
// hours. It returns how many orders turned out to be paid.
func (s *Server) CheckPayments(ctx context.Context) (int, error) {
	if !s.payments.enabled() {
		return 0, nil
	}
	hold := s.cfg().UnpaidHold.Seconds()
	// An order whose time to pay has run out gets one last check, because it is
	// about to be cancelled.
	rows, err := s.db.Query(ctx, `SELECT id,provider_order_id FROM orders WHERE provider_order_id IS NOT NULL AND payment_status IN ('pending','failed') AND created_at>now()-make_interval(secs=>$1)-interval '10 days' AND (payment_checked_at IS NULL OR payment_checked_at<now()-greatest(interval '5 minutes',least(interval '6 hours',(now()-created_at)/8)) OR (status='placed' AND created_at<now()-make_interval(secs=>$1) AND payment_checked_at<created_at+make_interval(secs=>$1))) ORDER BY payment_checked_at NULLS FIRST LIMIT 100`, hold)
	if err != nil {
		return 0, err
	}
	type open struct {
		ID            int64
		ProviderOrder string
	}
	orders, err := pgx.CollectRows(rows, pgx.RowToStructByPos[open])
	if err != nil {
		return 0, err
	}
	paid := 0
	for _, o := range orders {
		attempts, err := s.payments.orderPayments(ctx, o.ProviderOrder)
		var refused providerError
		if errors.As(err, &refused) && (refused.Status == http.StatusBadRequest || refused.Status == http.StatusNotFound) {
			// The provider does not know this order, for example after a change of
			// keys. Asking again later must not hold up the others.
			s.logger.Warn("payment check refused", "order_id", o.ID, "error", err)
		} else if err != nil {
			// The provider cannot be reached, so nothing is marked as checked.
			return paid, err
		}
		for _, payment := range attempts {
			if payment.Status != "captured" || payment.OrderID != o.ProviderOrder {
				continue
			}
			if _, err := s.recordPayment(ctx, payment); err != nil {
				return paid, err
			}
			paid++
		}
		if _, err := s.db.Exec(ctx, `UPDATE orders SET payment_checked_at=now() WHERE id=$1`, o.ID); err != nil {
			return paid, err
		}
	}
	return paid, nil
}

// recordRefund covers refunds made in the provider's own dashboard. Refunds made
// here are already recorded by the time the event arrives.
func (s *Server) recordRefund(ctx context.Context, refund razorpayRefund) (*int64, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var id int64
	err = tx.QueryRow(ctx, `WITH changed AS (UPDATE orders SET payment_status='refunded',provider_refund_id=$2,updated_at=now() WHERE provider_payment_id=$1 AND payment_status='paid' AND total_minor=$3 RETURNING id), noted AS (INSERT INTO audit_events(action,entity_type,entity_id) SELECT 'order.refunded_online','order',id FROM changed) SELECT id FROM changed`, refund.PaymentID, refund.ID, refund.Amount).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err == nil {
		err = s.issueCreditNote(ctx, tx, id)
	}
	if err != nil {
		return nil, err
	}
	return &id, tx.Commit(ctx)
}

// adminRefundOnline returns the full amount through the provider and closes the
// order. The order row stays locked, so two taps cannot refund twice.
func (s *Server) adminRefundOnline(w http.ResponseWriter, r *http.Request) {
	ctx, number := r.Context(), r.PathValue("number")
	fail := func(err error) {
		s.logger.Error("refund order", "order", number, "error", err)
		http.Error(w, "The refund did not go through. Nothing was changed here. Check the payment in your Razorpay dashboard before trying again.", http.StatusBadGateway)
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		fail(err)
		return
	}
	defer tx.Rollback(ctx)
	order, err := lockOrder(ctx, tx, number, 0)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(err)
		return
	}
	if !order.CanRefundOnline() {
		http.Error(w, "Only an order paid online can be refunded here", http.StatusConflict)
		return
	}
	var total int64
	var paymentID string
	if err := tx.QueryRow(ctx, `SELECT total_minor,COALESCE(provider_payment_id,'') FROM orders WHERE id=$1`, order.ID).Scan(&total, &paymentID); err != nil {
		fail(err)
		return
	}
	status := order.Status
	switch order.Status {
	case "placed", "processing":
		status, err = "cancelled", releaseOrderReservations(ctx, tx, order.ID)
	case "shipped", "delivered":
		status, err = "returned", restockOrder(ctx, tx, order.ID)
	}
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE orders SET status=$2,payment_status='refunded',updated_at=now() WHERE id=$1`, order.ID, status)
	}
	if err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,entity_type,entity_id) VALUES($1,'order.refunded_online','order',$2)`, currentUser(r).ID, order.ID)
	}
	if err == nil {
		err = s.issueCreditNote(ctx, tx, order.ID)
	}
	if err == nil {
		err = s.emailOrder(ctx, tx, order.ID, "order.refunded_online")
	}
	if err != nil {
		fail(err)
		return
	}
	// Money moves last, once every change here is known to work.
	refund, err := s.payments.refund(ctx, paymentID, number, total)
	if err != nil {
		fail(err)
		return
	}
	// Past this point the refund exists, so finish even if the browser has gone.
	ctx = context.WithoutCancel(ctx)
	if _, err = tx.Exec(ctx, `UPDATE orders SET provider_refund_id=$2 WHERE id=$1`, order.ID, refund.ID); err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		s.logger.Error("refund was made but not saved", "order", number, "refund", refund.ID, "error", err)
		http.Error(w, "The refund was made, but this order could not be updated. It will show as refunded shortly.", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/orders/"+number+"?saved=1", http.StatusSeeOther)
}
