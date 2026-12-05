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

  // 2. HTMX 422/409 validation & conflict fragment swapping
  document.addEventListener("htmx:beforeSwap", function (evt) {
    if (evt.detail.xhr && (evt.detail.xhr.status === 422 || evt.detail.xhr.status === 409)) {
      evt.detail.shouldSwap = true;
      evt.detail.isError = false;
    }
  });

  // 3. Toast manager (triggered via HX-Trigger: {"woodev:toast": {...}})
  window.woodevToast = function (opts) {
    var region = document.getElementById("toast-region");
    if (!region || !opts) return;
    var tone = opts.tone || "info";
    var toneBorder = "border-l-4 border-l-[var(--status-info-fg)]";
    if (tone === "ok") toneBorder = "border-l-4 border-l-[var(--status-ok-fg)]";
    else if (tone === "warn") toneBorder = "border-l-4 border-l-[var(--status-warn-fg)]";
    else if (tone === "err") toneBorder = "border-l-4 border-l-[var(--status-err-fg)]";
    var el = document.createElement("div");
    el.className = "rounded-md border border-[var(--border-strong)] bg-[var(--bg-elevated)] text-[var(--text-primary)] shadow-lg px-3.5 py-2.5 " + toneBorder;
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

  // 4. Modal helpers, ConfirmDestructive token guard & Site Name -> Slug auto-suggest
  document.addEventListener("input", function (e) {
    var inp = e.target;
    if (!inp || !inp.dataset) return;
    if (inp.dataset.slugSource) {
      var slugInp = document.getElementById(inp.dataset.slugSource);
      if (slugInp && slugInp.dataset.manualEdit !== "true") {
        var slug = inp.value.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 41);
        slugInp.value = slug;
        slugInp.dispatchEvent(new Event("input", { bubbles: true }));
      }
      return;
    }
    if (inp.dataset.slugTarget && e.isTrusted) {
      inp.dataset.manualEdit = inp.value.trim() !== "" ? "true" : "false";
      return;
    }
    if (!inp.dataset.confirmExpected) return;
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
        if (revBtn.textContent.trim() === "Hide") revBtn.textContent = "Reveal";
      } else {
        target.textContent = target.getAttribute("data-secret-val") || "";
        target.setAttribute("data-revealed", "true");
        revBtn.setAttribute("aria-label", "Hide secret");
        if (revBtn.textContent.trim() === "Reveal") revBtn.textContent = "Hide";
      }
      return;
    }

    var drawerTab = e.target.closest("[data-drawer-tab]");
    if (drawerTab) {
      window.woodevToggleDrawer(true);
      var tabId = drawerTab.getAttribute("data-drawer-tab");
      document.querySelectorAll("[data-drawer-tab]").forEach(function (b) {
        b.setAttribute("aria-selected", b.getAttribute("data-drawer-tab") === tabId ? "true" : "false");
      });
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

  // 7. Shared SSE Client with auto-reconnect & targeted HTMX sync (FND-11)
  function initSSE() {
    if (!document.body || document.body.getAttribute("data-sse-enabled") !== "true") return;
    if (typeof EventSource === "undefined") return;

    var es = null;
    var reconnectTimer = null;
    var pendingJobRefresh = {};
    var connectedCount = 0;

    function setBanner(connected) {
      var banner = document.getElementById("sse-disconnect-banner");
      if (banner) {
        if (connected) banner.classList.add("hidden");
        else banner.classList.remove("hidden");
      }
      var pill = document.getElementById("sse-live-status");
      if (pill) {
        pill.textContent = connected ? ("SSE: connected (#" + connectedCount + ")") : "SSE: reconnecting";
        pill.setAttribute("data-sse-state", connected ? "connected" : "reconnecting");
        pill.setAttribute("data-sse-reconnects", String(connectedCount));
      }
    }

    function refreshJobWidget(jobId) {
      if (!jobId || typeof htmx === "undefined") return;
      var el = document.querySelector('[data-job-progress-id="' + jobId + '"]');
      if (!el) return;
      if (pendingJobRefresh[jobId]) return;
      pendingJobRefresh[jobId] = setTimeout(function () {
        delete pendingJobRefresh[jobId];
        var target = document.getElementById("job-progress-" + jobId);
        if (target) {
          htmx.ajax("GET", "/jobs/" + encodeURIComponent(jobId), {
            target: "#job-progress-" + jobId,
            swap: "outerHTML"
          });
        }
      }, 60);
    }

    function dispatchBody(name, detail) {
      document.body.dispatchEvent(new CustomEvent(name, { bubbles: true, detail: detail }));
    }

    function connect() {
      if (es) {
        try { es.close(); } catch (_) {}
      }
      es = new EventSource("/events?topics=jobs,sites,services");

      es.addEventListener("connected", function (evt) {
        connectedCount++;
        setBanner(true);
        dispatchBody("woodev:sse-connected", evt.data);
        // Re-sync live views after reconnect (including daemon restart).
        dispatchBody("woodev:jobs-refresh", true);
        dispatchBody("woodev:sites-refresh", true);
        dispatchBody("woodev:services-refresh", true);
        document.querySelectorAll("[data-job-progress-id]").forEach(function (el) {
          refreshJobWidget(el.getAttribute("data-job-progress-id"));
        });
      });

      es.addEventListener("JobUpdated", function (evt) {
        try {
          var payload = JSON.parse(evt.data);
          refreshJobWidget(payload.job_id);
          dispatchBody("woodev:jobs-refresh", payload);
        } catch (_) {}
      });

      es.addEventListener("SiteStatusChanged", function (evt) {
        try {
          dispatchBody("woodev:sites-refresh", JSON.parse(evt.data));
        } catch (_) {}
      });

      es.addEventListener("ServiceStatusChanged", function (evt) {
        try {
          dispatchBody("woodev:services-refresh", JSON.parse(evt.data));
        } catch (_) {}
      });

      es.onerror = function () {
        setBanner(false);
        if (es && es.readyState === EventSource.CLOSED && !reconnectTimer) {
          reconnectTimer = setTimeout(function () {
            reconnectTimer = null;
            connect();
          }, 800);
        }
      };
    }

    connect();
    window.addEventListener("beforeunload", function () {
      if (es) es.close();
    });
  }

  // 8. Shared LogViewer SSE Controller (LOG-02)
  var activeLogStreams = new Map();

  function cleanupDetachedLogViewers() {
    activeLogStreams.forEach(function (state, el) {
      if (!document.body.contains(el)) {
        if (state.es) {
          try { state.es.close(); } catch (_) {}
        }
        activeLogStreams.delete(el);
      }
    });
  }

  function mountLogViewer(el) {
    if (!el || activeLogStreams.has(el) || typeof EventSource === "undefined") return;
    var srcSel = el.querySelector("[data-lv-source]");
    var lvlSel = el.querySelector("[data-lv-level]");
    var qInp = el.querySelector("[data-lv-query]");
    var followBtn = el.querySelector("[data-lv-follow]");
    var clearBtn = el.querySelector("[data-lv-clear]");
    var dlLink = el.querySelector("[data-lv-download]");
    var statusEl = el.querySelector("[data-lv-status]");
    var output = el.querySelector("[data-lv-output]");
    if (!srcSel || !output) return;

    var state = { es: null, follow: true, debounce: null };
    activeLogStreams.set(el, state);

    function setStatus(txt) {
      if (statusEl) statusEl.textContent = txt;
    }

    function clearOutput(emptyMsg) {
      output.innerHTML = "";
      var emp = document.createElement("div");
      emp.setAttribute("data-lv-empty", "true");
      emp.className = "px-3 py-6 text-center text-[12px] text-[var(--text-muted)]";
      emp.textContent = emptyMsg || "No matching log lines yet.";
      output.appendChild(emp);
    }

    function appendLine(entry) {
      var emp = output.querySelector("[data-lv-empty]");
      if (emp) emp.remove();
      var row = document.createElement("div");
      row.setAttribute("data-log-line", "true");
      row.setAttribute("data-log-level", entry.level || "info");
      var cls = "px-3 py-0.5 whitespace-pre-wrap break-all ";
      if (entry.level === "error") {
        cls += "bg-[var(--status-err-bg)]/55 text-[var(--status-err-fg)] font-medium";
      } else if (entry.level === "warn") {
        cls += "bg-[var(--status-warn-bg)]/45 text-[var(--status-warn-fg)]";
      } else {
        cls += "text-[var(--text-primary)]";
      }
      row.className = cls;
      row.textContent = entry.text || "";
      output.appendChild(row);
      while (output.childNodes.length > 2000) {
        output.removeChild(output.firstChild);
      }
      if (state.follow) {
        output.scrollTop = output.scrollHeight;
      }
    }

    function reconnect() {
      if (state.es) {
        try { state.es.close(); } catch (_) {}
        state.es = null;
      }
      var source = srcSel.value || el.getAttribute("data-initial-source") || "";
      if (dlLink) {
        dlLink.setAttribute("href", "/logs/download?source=" + encodeURIComponent(source));
      }
      if (!source) {
        clearOutput("No log source selected.");
        setStatus("Idle");
        return;
      }
      clearOutput("Waiting for log entries…");
      var level = lvlSel ? lvlSel.value : "all";
      var q = qInp ? qInp.value.trim() : "";
      var url = "/logs/stream?source=" + encodeURIComponent(source) +
        "&level=" + encodeURIComponent(level) +
        "&q=" + encodeURIComponent(q) +
        "&follow=" + (state.follow ? "true" : "false");
      setStatus(state.follow ? "Connecting…" : "Paused");

      var es = new EventSource(url);
      state.es = es;

      es.addEventListener("connected", function () {
        setStatus(state.follow ? "Live" : "Paused");
      });
      es.addEventListener("LogLine", function (evt) {
        try {
          appendLine(JSON.parse(evt.data));
        } catch (_) {}
      });
      es.addEventListener("LogError", function (evt) {
        try {
          var d = JSON.parse(evt.data);
          setStatus("Error");
          clearOutput(d.error || "Failed to stream log.");
        } catch (_) {}
        es.close();
      });
      es.onerror = function () {
        if (!state.follow) {
          es.close();
          return;
        }
        setStatus("Reconnecting…");
      };
    }

    srcSel.addEventListener("change", reconnect);
    if (lvlSel) lvlSel.addEventListener("change", reconnect);
    if (qInp) {
      qInp.addEventListener("input", function () {
        clearTimeout(state.debounce);
        state.debounce = setTimeout(reconnect, 220);
      });
    }
    if (followBtn) {
      followBtn.addEventListener("click", function () {
        state.follow = !state.follow;
        followBtn.setAttribute("data-lv-follow", state.follow ? "true" : "false");
        followBtn.textContent = state.follow ? "Following" : "Paused";
        followBtn.className = state.follow
          ? "h-7 px-2.5 rounded text-[11.5px] font-medium border border-[var(--border-default)] bg-[var(--accent)] text-white"
          : "h-7 px-2.5 rounded text-[11.5px] font-medium border border-[var(--border-default)] bg-[var(--bg-surface)] text-[var(--text-secondary)]";
        reconnect();
      });
    }
    if (clearBtn) {
      clearBtn.addEventListener("click", function () {
        clearOutput("Cleared. New log lines will appear here.");
      });
    }

    reconnect();
  }

  function initLogViewers() {
    cleanupDetachedLogViewers();
    document.querySelectorAll('[data-log-viewer="true"]').forEach(mountLogViewer);
  }

  document.addEventListener("htmx:afterSwap", initLogViewers);

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", function () {
      initSSE();
      initLogViewers();
    });
  } else {
    initSSE();
    initLogViewers();
  }
})();
