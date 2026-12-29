const slides = document.querySelectorAll('.features article');
const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)');
let animation;
let rotation;

function animateFeature(slide) {
  if (!window.gsap) return;
  animation = gsap.context(() => {
    const float = { repeat: -1, yoyo: true, ease: 'sine.inOut' };
    gsap.to('.feature-star', { ...float, scale: 0.65, transformOrigin: 'center', duration: 1.2, stagger: 0.5 });
    gsap.to('.feature-badge', { ...float, y: '-=10', duration: 2 });
    gsap.to('.feature-branch', { ...float, y: '+=8', duration: 1.8 });
    gsap.to('.feature-pointer', { ...float, x: '-=6', y: '-=9', duration: 1.5 });
    gsap.from('.feature-branch, .feature-badge', {
      scale: 0.7, transformOrigin: 'center', duration: 0.65, stagger: 0.1, ease: 'back.out(2)',
    });
  }, slide);
}

let current = 0;

function showFeature(index) {
  animation?.revert();
  slides[current].setAttribute('aria-hidden', 'true');
  current = index;
  slides[current].removeAttribute('aria-hidden');
  if (!reducedMotion.matches && !document.hidden) animateFeature(slides[current]);
}

function updateRotation() {
  clearInterval(rotation);
  showFeature(reducedMotion.matches ? 0 : current);
  if (!reducedMotion.matches && !document.hidden) {
    rotation = setInterval(() => showFeature((current + 1) % slides.length), 6000);
  }
}

reducedMotion.addEventListener('change', updateRotation);
document.addEventListener('visibilitychange', updateRotation);
updateRotation();
