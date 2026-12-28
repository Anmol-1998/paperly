package httpserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

// orderState is the part of an order that decides which actions are allowed.
type orderState struct {
	ID                                         int64
	Status, Payment, PaymentMethod, CODRequest string
}

func (o orderState) unpaid() bool { return o.Payment == "pending" || o.Payment == "failed" }

// Closed reports whether an administrator has no action left on the order.
func (o orderState) Closed() bool {
	return !o.CanApproveCOD() && !o.CanProcess() && !o.CanShip() && !o.CanDeliver() && !o.CanCancel() && !o.CanRecordCash() && !o.CanRefundCash() && !o.CanRefundOnline() && !o.CanReturnUnpaid()
}

// CanPay reports whether the customer can still pay online. An approved cash on
// delivery order can also be paid online until it is sent.
func (o orderState) CanPay() bool {
	return o.unpaid() && (o.Status == "placed" || o.Status == "processing")
}
func (o orderState) CanEditDelivery() bool {
	return o.Status == "placed" || o.Status == "processing"
}
func (o orderState) CanRefundOnline() bool { return o.PaymentMethod == "online" && o.Payment == "paid" }

func (o orderState) CanRequestCOD() bool {
	return o.Status == "placed" && o.unpaid() && o.CODRequest == "none"
}
func (o orderState) CanApproveCOD() bool {
	return o.Status == "placed" && o.unpaid() && o.PaymentMethod == "online"
}
func (o orderState) CanDeclineCOD() bool {
	return o.Status == "placed" && o.unpaid() && o.CODRequest == "requested"
}
func (o orderState) CanProcess() bool {
	return o.Status == "placed" && (o.Payment == "paid" || (o.PaymentMethod == "cod" && o.unpaid()))
}
func (o orderState) CanShip() bool    { return o.Status == "processing" && o.Payment != "refunded" }
func (o orderState) CanDeliver() bool { return o.Status == "shipped" }
func (o orderState) CanCancel() bool {
	return (o.Status == "placed" || o.Status == "processing") && (o.unpaid() || o.Payment == "refunded")
}
func (o orderState) CanRecordCash() bool {
	return o.PaymentMethod == "cod" && o.unpaid() && (o.Status == "shipped" || o.Status == "delivered")
}

// CanReturnUnpaid also covers a sent order that was refunded in the payment
// provider's own dashboard.
func (o orderState) CanReturnUnpaid() bool {
	return (o.Status == "shipped" && o.unpaid()) || ((o.Status == "shipped" || o.Status == "delivered") && o.Payment == "refunded")
}
func (o orderState) CanRefundCash() bool {
	return o.PaymentMethod == "cod" && o.Payment == "paid" && (o.Status == "shipped" || o.Status == "delivered")
}

type orderAction struct {
	allowed func(orderState) bool
	update  string
	audit   string
	restock bool
	denied  string
	args    []any // Values for $2 and up in update.
}

// adminOrderActions are the changes an administrator can make besides moving an
// order along its fulfilment steps. Each one runs in a single transaction with
// the order row locked, and is recorded in the audit trail.
var adminOrderActions = map[string]orderAction{
	"approve-cod":   {allowed: orderState.CanApproveCOD, update: `payment_method='cod',cod_request='approved',payment_status='pending'`, audit: "order.cod_approved", denied: "Cash on delivery can only be approved for an unpaid order that has just been placed"},
	"decline-cod":   {allowed: orderState.CanDeclineCOD, update: `cod_request='declined'`, audit: "order.cod_declined", denied: "There is no open cash on delivery request for this order"},
	"record-cash":   {allowed: orderState.CanRecordCash, update: `payment_status='paid'`, audit: "order.cash_recorded", denied: "Cash can only be recorded for an unpaid cash on delivery order that has been sent"},
	"return-unpaid": {allowed: orderState.CanReturnUnpaid, update: `status='returned'`, audit: "order.returned_unpaid", restock: true, denied: "Only an unpaid parcel that has been sent can be returned here"},
	"refund-cash":   {allowed: orderState.CanRefundCash, update: `status='returned',payment_status='refunded'`, audit: "order.cash_refunded", restock: true, denied: "Only a paid cash on delivery order that has been sent can be refunded here"},
}

func (s *Server) adminOrderAction(w http.ResponseWriter, r *http.Request) {
	action, ok := adminOrderActions[r.PathValue("action")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if s.applyOrderAction(w, r, action, 0) {
		http.Redirect(w, r, "/admin/orders/"+r.PathValue("number")+"?saved=1", http.StatusSeeOther)
	}
}

func (s *Server) requestCOD(w http.ResponseWriter, r *http.Request) {
	action := orderAction{allowed: orderState.CanRequestCOD, update: `cod_request='requested'`, audit: "order.cod_requested", denied: "Cash on delivery cannot be requested for this order"}
	if s.applyOrderAction(w, r, action, currentUser(r).ID) {
		http.Redirect(w, r, "/orders/"+r.PathValue("number"), http.StatusSeeOther)
	}
}

// applyOrderAction writes an error response and returns false when the action is
// not possible. A non-zero ownerID limits it to that customer's own orders.
func (s *Server) applyOrderAction(w http.ResponseWriter, r *http.Request, action orderAction, ownerID int64) bool {
	ctx := r.Context()
	fail := func(err error) bool {
		s.logger.Error("order action", "action", action.audit, "error", err)
		http.Error(w, "Unable to update order", http.StatusInternalServerError)
		return false
	}
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback(ctx)
	order, err := lockOrder(ctx, tx, r.PathValue("number"), ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return false
	}
	if err != nil {
		return fail(err)
	}
	if !action.allowed(order) {
		http.Error(w, action.denied, http.StatusConflict)
		return false
	}
	if action.restock {
		if err := restockOrder(ctx, tx, order.ID); err != nil {
			return fail(err)
		}
		// The goods are back, so any tax invoice is taken back too.
		if err := s.issueCreditNote(ctx, tx, order.ID); err != nil {
			return fail(err)
		}
	}
	// action.update is a constant. User input is only ever passed in action.args.
	if _, err := tx.Exec(ctx, `UPDATE orders SET `+action.update+`,updated_at=now() WHERE id=$1`, append([]any{order.ID}, action.args...)...); err != nil {
		return fail(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,entity_type,entity_id) VALUES($1,$2,'order',$3)`, currentUser(r).ID, action.audit, order.ID); err != nil {
		return fail(err)
	}
	if err := s.emailOrder(ctx, tx, order.ID, action.audit); err != nil {
		return fail(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fail(err)
	}
	return true
}

func lockOrder(ctx context.Context, tx pgx.Tx, number string, ownerID int64) (orderState, error) {
	var o orderState
	err := tx.QueryRow(ctx, `SELECT id,status,payment_status,payment_method,cod_request FROM orders WHERE order_number=$1 AND ($2::bigint=0 OR user_id=$2) FOR UPDATE`, number, ownerID).Scan(&o.ID, &o.Status, &o.Payment, &o.PaymentMethod, &o.CODRequest)
	return o, err
}

// releaseOrderReservations puts stock held for an unsent order back on sale.
func releaseOrderReservations(ctx context.Context, tx pgx.Tx, orderID int64) error {
	return moveOrderStock(ctx, tx, orderID, `reserved=reserved-$2`, `reserved>=$2`)
}

// shipOrderStock removes sent items from the shelf along with their reservation.
func shipOrderStock(ctx context.Context, tx pgx.Tx, orderID int64) error {
	return moveOrderStock(ctx, tx, orderID, `on_hand=on_hand-$2,reserved=reserved-$2`, `reserved>=$2`)
}

// restockOrder puts returned items back on the shelf.
func restockOrder(ctx context.Context, tx pgx.Tx, orderID int64) error {
	return moveOrderStock(ctx, tx, orderID, `on_hand=on_hand+$2`, `true`)
}

func moveOrderStock(ctx context.Context, tx pgx.Tx, orderID int64, change, guard string) error {
	// Rows are locked in SKU order, as at checkout, so transactions queue
	// instead of deadlocking.
	rows, err := tx.Query(ctx, `SELECT sku_id,sum(quantity)::int FROM order_items WHERE order_id=$1 GROUP BY sku_id ORDER BY sku_id`, orderID)
	if err != nil {
		return err
	}
	type line struct {
		SKUID    int64
		Quantity int
	}
	lines, err := pgx.CollectRows(rows, pgx.RowToStructByPos[line])
	if err != nil {
		return err
	}
	for _, x := range lines {
		tag, err := tx.Exec(ctx, `UPDATE inventory_stock SET `+change+`,version=version+1,updated_at=now() WHERE sku_id=$1 AND $2::int>0 AND `+guard, x.SKUID, x.Quantity)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("inventory reservation is inconsistent")
		}
	}
	return nil
}

// ExpireUnpaidOrders cancels online orders that are still unpaid after the hold
// time and puts their stock back on sale. It returns how many were cancelled. An
// order whose payment was started waits until the provider has been asked about it
// after the hold time, or for one more day if the provider cannot be reached.
func (s *Server) ExpireUnpaidOrders(ctx context.Context) (int, error) {
	count := 0
	for {
		expired, err := s.expireOneOrder(ctx)
		if err != nil || !expired {
			return count, err
		}
		count++
	}
}

func (s *Server) expireOneOrder(ctx context.Context) (bool, error) {
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var id int64
	err = tx.QueryRow(ctx, `SELECT id FROM orders WHERE status='placed' AND payment_status IN ('pending','failed') AND payment_method='online' AND created_at<now()-make_interval(secs=>$1) AND (provider_order_id IS NULL OR payment_checked_at>=created_at+make_interval(secs=>$1) OR created_at<now()-make_interval(secs=>$1)-interval '1 day') ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED`, s.cfg().UnpaidHold.Seconds()).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := releaseOrderReservations(ctx, tx, id); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET status='cancelled',updated_at=now() WHERE id=$1`, id); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(action,entity_type,entity_id) VALUES('order.expired_unpaid','order',$1)`, id); err != nil {
		return false, err
	}
	if err := s.emailOrder(ctx, tx, id, "order.expired_unpaid"); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// RunBackgroundJobs runs until ctx is cancelled.
func (s *Server) RunBackgroundJobs(ctx context.Context) {
	go s.sendEmails(ctx)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		// Another running copy of the app may have saved new settings.
		if err := s.ReloadSettings(ctx); err != nil && ctx.Err() == nil {
			s.logger.Error("reload shop settings", "error", err)
		}
		if err := s.RemoveOldGuests(ctx); err != nil && ctx.Err() == nil {
			s.logger.Error("remove old guests", "error", err)
		}
		if n, err := s.CheckPayments(ctx); err != nil && ctx.Err() == nil {
			s.logger.Error("check payments", "error", err)
		} else if n > 0 {
			s.logger.Info("found payments that were not reported", "count", n)
		}
		if n, err := s.ExpireUnpaidOrders(ctx); err != nil && ctx.Err() == nil {
			s.logger.Error("expire unpaid orders", "error", err)
		} else if n > 0 {
			s.logger.Info("expired unpaid orders", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) sendEmails(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		if err := s.SendQueuedEmails(ctx); err != nil && ctx.Err() == nil {
			s.logger.Error("send emails", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type OrderEvent struct {
	Text, Actor string
	At          time.Time
}

var auditText = map[string]string{
	"order.cod_requested": "Cash on delivery requested", "order.cod_approved": "Cash on delivery approved",
	"order.cod_declined": "Cash on delivery declined", "order.cash_recorded": "Cash received",
	"order.returned_unpaid": "Parcel came back, stock added back", "order.cash_refunded": "Cash refunded, stock added back",
	"order.created_by_shop": "Order made by the shop", "order.counter_sale": "Paid in cash and handed over",
	"order.delivery_updated": "Delivery details changed",
	"order.paid_online":      "Paid online", "order.payment_failed": "Online payment failed", "order.refunded_online": "Payment refunded",
	"order.expired_unpaid": "Cancelled: payment time ran out", "order.cancelled_by_customer": "Cancelled by the customer",
}

func (s *Server) orderHistory(ctx context.Context, number string) ([]OrderEvent, error) {
	rows, err := s.db.Query(ctx, `SELECT a.action,COALESCE(a.details->>'to_status',''),COALESCE(u.full_name,'System'),a.created_at FROM audit_events a LEFT JOIN users u ON u.id=a.actor_user_id WHERE a.entity_type='order' AND a.entity_id=(SELECT id FROM orders WHERE order_number=$1) ORDER BY a.created_at,a.id`, number)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []OrderEvent
	for rows.Next() {
		var action, to string
		var e OrderEvent
		if err := rows.Scan(&action, &to, &e.Actor, &e.At); err != nil {
			return nil, err
		}
		e.Text = auditText[action]
		if action == "order.status_updated" {
			e.Text = "Moved to " + to
		} else if e.Text == "" {
			e.Text = action
		}
		events = append(events, e)
	}
	return events, rows.Err()
}
