// The film: it plays while it is on screen, its steps follow it, and a step jumps to its place.
const film = document.getElementById("film");
const steps = [...document.querySelectorAll("#steps button")];
if (matchMedia("(prefers-color-scheme: light)").matches) film.poster = "media/film-light.jpg";

const mark = (now) => {
  for (const step of steps) step.removeAttribute("aria-current");
  now.setAttribute("aria-current", "step");
};
film.addEventListener("timeupdate", () => mark(steps.findLast((step) => film.currentTime + 0.1 >= step.dataset.at) ?? steps[0]));
for (const step of steps)
  step.addEventListener("click", () => {
    mark(step);
    film.currentTime = step.dataset.at;
    film.play();
  });

// Nothing moves by itself for a visitor who asked for less motion, and a film
// the visitor stopped stays stopped.
if (!matchMedia("(prefers-reduced-motion: reduce)").matches) {
  let seen = false;
  let stopped = false;
  film.addEventListener("pause", () => (stopped = seen && !film.ended));
  film.addEventListener("play", () => (stopped = false));
  new IntersectionObserver(
    ([entry]) => {
      seen = entry.isIntersecting;
      if (!seen) film.pause();
      else if (!stopped) film.play().catch(() => {});
    },
    { threshold: 0.4 },
  ).observe(film);
}

for (const button of document.querySelectorAll(".copy"))
  button.addEventListener("click", async () => {
    const code = button.nextElementSibling;
    try {
      await navigator.clipboard.writeText(code.textContent);
      button.textContent = "Copied";
    } catch {
      getSelection().selectAllChildren(code);
      button.textContent = "Selected";
    }
    setTimeout(() => (button.textContent = "Copy"), 2000);
  });
