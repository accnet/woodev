(function () {
  "use strict";

  // 1. Theme (light / dark / system)
  function applyTheme(mode) {
    var effective = mode;
    if (mode === "system" || !mode) {
      effective = window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
    }
    document.documentElement.setAttribute("data-theme", effective);
    document.documentElement.setAttribute("data-theme-pref", mode || "system");
  }

  window.woodevSetTheme = function (mode) {
    try { localStorage.setItem("woodev-theme", mode); } catch (_) {}
    applyTheme(mode);
  };

  window.woodevCycleTheme = function () {
    var cur = document.documentElement.getAttribute("data-theme-pref") || "system";
    var next = cur === "system" ? "light" : (cur === "light" ? "dark" : "system");
    window.woodevSetTheme(next);
  };

  window.matchMedia("(prefers-color-scheme: dark)").addEventListener("change", function () {
    if ((document.documentElement.getAttribute("data-theme-pref") || "system") === "system") {
      applyTheme("system");
    }
  });

  // 2. HTMX 422 validation fragment swapping
  document.addEventListener("htmx:beforeSwap", function (evt) {
    if (evt.detail.xhr && evt.detail.xhr.status === 422) {
      evt.detail.shouldSwap = true;
      evt.detail.isError = false;
    }
  });

  // 3. Toast manager (triggered via HX-Trigger: {"woodev:toast": {...}})
  window.woodevToast = function (opts) {
    var region = document.getElementById("toast-region");
    if (!region || !opts) return;
    var tone = opts.tone || "info";
    var el = document.createElement("div");
    el.className = "woodev-toast woodev-toast-" + tone;
    el.setAttribute("role", tone === "err" ? "alert" : "status");
    var title = document.createElement("div");
    title.className = "font-medium text-[13px]";
    title.textContent = opts.title || "Notification";
    var msg = document.createElement("div");
    msg.className = "text-[12px] text-[var(--text-secondary)] mt-0.5";
    msg.textContent = opts.message || "";
    var closeBtn = document.createElement("button");
    closeBtn.type = "button";
    closeBtn.className = "text-[12px] text-[var(--text-muted)] hover:text-[var(--text-primary)] ml-3 shrink-0";
    closeBtn.setAttribute("aria-label", "Dismiss notification");
    closeBtn.textContent = "×";
    closeBtn.onclick = function () { el.remove(); };
    var wrap = document.createElement("div");
    wrap.className = "flex items-start justify-between gap-2";
    var textCol = document.createElement("div");
    textCol.appendChild(title);
    if (opts.message) textCol.appendChild(msg);
    wrap.appendChild(textCol);
    wrap.appendChild(closeBtn);
    el.appendChild(wrap);
    region.appendChild(el);
    if (tone !== "err" && tone !== "warn") {
      setTimeout(function () { if (el.parentNode) el.remove(); }, 5000);
    }
  };

  document.body && document.body.addEventListener("woodev:toast", function (e) {
    window.woodevToast(e.detail);
  });

  // 4. Modal helpers & ConfirmDestructive token guard
  document.addEventListener("input", function (e) {
    var inp = e.target;
    if (!inp || !inp.dataset || !inp.dataset.confirmExpected) return;
    var btnId = inp.dataset.confirmBtn;
    var btn = btnId ? document.getElementById(btnId) : null;
    if (!btn) return;
    var matched = inp.value === inp.dataset.confirmExpected;
    btn.disabled = !matched;
    btn.setAttribute("aria-disabled", matched ? "false" : "true");
  });

  document.addEventListener("woodev:modal-close", function () {
    var root = document.getElementById("modal-root");
    if (root) root.innerHTML = "";
  });

  // 5. Copy & Secret reveal helpers
  document.addEventListener("click", function (e) {
    var copyBtn = e.target.closest("[data-copy-text]");
    if (copyBtn) {
      var txt = copyBtn.getAttribute("data-copy-text") || "";
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(txt).catch(function () {});
      }
      var orig = copyBtn.getAttribute("data-orig-label") || copyBtn.textContent;
      copyBtn.setAttribute("data-orig-label", orig);
      copyBtn.textContent = "Copied";
      setTimeout(function () { copyBtn.textContent = orig; }, 1800);
      return;
    }

    var revBtn = e.target.closest("[data-reveal-target]");
    if (revBtn) {
      var target = document.getElementById(revBtn.getAttribute("data-reveal-target"));
      if (!target) return;
      var shown = target.getAttribute("data-revealed") === "true";
      if (shown) {
        target.textContent = "••••••••••••";
        target.setAttribute("data-revealed", "false");
        revBtn.setAttribute("aria-label", "Reveal secret");
      } else {
        target.textContent = target.getAttribute("data-secret-val") || "";
        target.setAttribute("data-revealed", "true");
        revBtn.setAttribute("aria-label", "Hide secret");
      }
      return;
    }

    var drawerToggle = e.target.closest("[data-drawer-toggle]");
    if (drawerToggle) {
      window.woodevToggleDrawer();
    }
  });

  // 6. Global Bottom Drawer & Keyboard Shortcuts
  window.woodevToggleDrawer = function (forceOpen) {
    var drawer = document.getElementById("bottom-drawer");
    if (!drawer) return;
    var isOpen = drawer.getAttribute("data-open") === "true";
    var next = typeof forceOpen === "boolean" ? forceOpen : !isOpen;
    drawer.setAttribute("data-open", next ? "true" : "false");
    var body = document.getElementById("bottom-drawer-body");
    if (body) body.style.display = next ? "block" : "none";
  };

  document.addEventListener("woodev:drawer-open", function () {
    window.woodevToggleDrawer(true);
  });

  document.addEventListener("keydown", function (e) {
    var tag = (e.target && e.target.tagName) ? e.target.tagName.toLowerCase() : "";
    var inInput = tag === "input" || tag === "textarea" || tag === "select" || (e.target && e.target.isContentEditable);
    if (e.ctrlKey && e.key === "`") {
      e.preventDefault();
      window.woodevToggleDrawer();
      return;
    }
    if (e.key === "Escape") {
      var root = document.getElementById("modal-root");
      if (root && root.innerHTML.trim() !== "") {
        root.innerHTML = "";
      }
      return;
    }
    if (!inInput && e.key === "/") {
      var search = document.querySelector('input[type="search"]');
      if (search) {
        e.preventDefault();
        search.focus();
      }
    }
  });
})();
