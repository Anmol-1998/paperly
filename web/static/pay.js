const button = document.getElementById('pay-button');
const status = document.getElementById('pay-status');
const form = document.getElementById('pay-form');
const d = button.dataset;

function open() {
  if (!window.Razorpay) {
    status.textContent = 'The payment form did not load. Check your connection and reload this page.';
    return;
  }
  const checkout = new window.Razorpay({
    key: d.key, order_id: d.order, name: d.name, description: d.description,
    prefill: { name: d.customer, email: d.email, contact: d.phone },
    theme: { color: d.colour },
    modal: { ondismiss: () => { status.textContent = 'You have not paid yet. Your items are still held.'; } },
    handler: (result) => {
      status.textContent = 'Checking your payment. Please keep this page open.';
      button.disabled = true;
      for (const name of ['razorpay_payment_id', 'razorpay_order_id', 'razorpay_signature']) {
        form.elements[name].value = result[name] || '';
      }
      form.submit();
    },
  });
  checkout.on('payment.failed', () => { status.textContent = 'That payment did not go through. You can try again.'; });
  checkout.open();
}
button.addEventListener('click', open);
open();
