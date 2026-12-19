import { $$ } from "./lib";

/** Shows one `section[data-step]` and updates the step indicator. */
export function showStep(n: number, indicatorId = "wiz-steps"): void {
  for (const s of $$<HTMLElement>("section[data-step]")) s.hidden = Number(s.dataset.step) !== n;
  for (const li of $$<HTMLLIElement>(`#${indicatorId} li`)) {
    const i = Number(li.dataset.step);
    if (i === n) li.setAttribute("aria-current", "step");
    else li.removeAttribute("aria-current");
    li.classList.toggle("done", i < n);
    const label = li.querySelector(".step-n");
    if (label) label.textContent = `Langkah ${i + 1}${i < n ? " · selesai" : ""}`;
  }
  window.scrollTo({ top: 0 });
  const h1 = document.querySelector<HTMLElement>(`section[data-step="${n}"] h1`);
  h1?.focus({ preventScroll: true });
}
