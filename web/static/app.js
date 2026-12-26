// Shows the typed name on the product picture.
const field = document.querySelector('[data-name-preview]');
const tag = document.querySelector('[data-name-tag]');
if (field && tag) {
  const show = () => { tag.textContent = field.value.trim(); tag.hidden = !tag.textContent; };
  field.addEventListener('input', show);
  show();
}
document.querySelector('[data-print]')?.addEventListener('click', () => window.print());
