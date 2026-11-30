const form = document.querySelector('form');
document.querySelector('#show-password').addEventListener('change', event => {
  for (const field of form.querySelectorAll('[name^="password"]')) {
    field.type = event.target.checked ? 'text' : 'password';
  }
});
form.addEventListener('submit', () => {
  const button = form.querySelector('button');
  button.disabled = true;
  button.textContent = 'Submitting…';
});

const confirmation = form.elements.namedItem('password_confirmation');
function validatePasswords() {
  const password = form.elements.namedItem('password');
  const length = Array.from(password.value).length;
  password.setCustomValidity(length < 15 || length > 128 ? 'Enter 15 to 128 characters.' : '');
  if (confirmation) {
    confirmation.setCustomValidity(confirmation.value === password.value ? '' : 'Passwords must match.');
  }
}
form.addEventListener('input', validatePasswords);
