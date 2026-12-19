import { $, boot } from "./lib";

boot(() => {
  $("#print-btn")?.addEventListener("click", () => window.print());
  // Give fonts and layout a moment before opening the dialog.
  setTimeout(() => window.print(), 400);
});
