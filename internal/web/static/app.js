// Dropdown menus are <details class="menu">: close them on a click outside,
// on Escape, and when another one opens.
(function () {
  "use strict";

  function closeAll(except) {
    document.querySelectorAll("details.menu[open]").forEach(function (d) {
      if (d !== except && !d.contains(except)) d.removeAttribute("open");
    });
  }

  document.addEventListener("click", function (e) {
    var inside = e.target.closest && e.target.closest("details.menu");
    closeAll(inside);
  });
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape") closeAll(null);
  });
  document.addEventListener("toggle", function (e) {
    var d = e.target;
    if (!d.matches || !d.matches("details.menu") || !d.open) return;
    closeAll(d);
    var first = d.querySelector(".menu-form input, .menu-form textarea");
    if (first) first.focus();
  }, true);
})();
