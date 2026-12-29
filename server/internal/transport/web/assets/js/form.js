const form = document.querySelector('form');
for (const toggle of form.querySelectorAll('.password-toggle')) {
  const field = document.getElementById(toggle.getAttribute('aria-controls'));
  toggle.hidden = false;
  toggle.addEventListener('click', () => {
    const reveal = field.type === 'password';
    field.type = reveal ? 'text' : 'password';
    toggle.setAttribute('aria-pressed', String(reveal));
  });
}

form.addEventListener('submit', () => {
  const button = form.querySelector('button[type=submit]');
  button.disabled = true;
  button.textContent = 'Submitting…';
});

const confirmation = form.elements.namedItem('password_confirmation');
function validatePasswords() {
  const password = form.elements.namedItem('password');
  const length = Array.from(password.value).length;
  password.setCustomValidity(length < 8 || length > 128 ? 'Enter 8 to 128 characters.' : '');
  if (confirmation) {
    confirmation.setCustomValidity(confirmation.value === password.value ? '' : 'Passwords must match.');
  }
}
if (form.elements.namedItem('password')) form.addEventListener('input', validatePasswords);

const strength = form.querySelector('.password-strength');
if (strength && window.zxcvbn) {
  const password = form.elements.namedItem('password');
  const label = strength.querySelector('.strength-label');
  let pending;
  function updateStrength() {
    // Bound the estimator's work on long pastes. Validate the full value separately.
    const value = password.value.slice(0, 100);
    let level = '';
    if (value) {
      const score = window.zxcvbn(value).score;
      level = Array.from(value).length < 8 || score < 2 ? 'Low' : score < 4 ? 'Medium' : 'High';
    }
    if (label.textContent !== level) {
      label.textContent = level;
      strength.dataset.level = level;
    }
  }
  password.addEventListener('input', () => {
    clearTimeout(pending);
    pending = setTimeout(updateStrength, 150);
  });
  updateStrength();
}
