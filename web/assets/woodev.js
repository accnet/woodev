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
    if (typeof window.woodevSyncTerminalThemes === "function") {
      window.woodevSyncTerminalThemes(effective);
    }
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
    el.className = "hui-toast-card rounded-xl border border-[var(--border-default)] bg-[var(--bg-elevated)] text-[var(--text-primary)] shadow-[var(--shadow-elevated)] px-3.5 py-2.5 " + toneBorder;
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

    var openTermTrigger = e.target.closest("[data-open-terminal-drawer]");
    if (openTermTrigger) {
      window.woodevSelectDrawerTab("terminal");
      return;
    }

    var drawerTab = e.target.closest("[data-drawer-tab]");
    if (drawerTab) {
      window.woodevSelectDrawerTab(drawerTab.getAttribute("data-drawer-tab"));
      return;
    }

    var drawerToggle = e.target.closest("[data-drawer-toggle]");
    if (drawerToggle) {
      window.woodevToggleDrawer();
    }
  });

  // 6. Global Bottom Drawer & Keyboard Shortcuts
  var DRAWER_TAB_ACTIVE = "inline-flex items-center gap-1.5 px-2.5 h-6 rounded-md text-[12px] font-medium bg-[var(--bg-surface)] text-[var(--text-primary)] shadow-[var(--shadow-xs)] border border-[var(--border-default)] transition-all duration-150 cursor-pointer";
  var DRAWER_TAB_IDLE = "inline-flex items-center gap-1.5 px-2.5 h-6 rounded-md text-[12px] font-medium text-[var(--text-secondary)] hover:text-[var(--text-primary)] transition-colors duration-150 cursor-pointer";

  window.woodevSelectDrawerTab = function (tabId) {
    window.woodevToggleDrawer(true);
    document.querySelectorAll("[data-drawer-tab]").forEach(function (b) {
      var active = b.getAttribute("data-drawer-tab") === tabId;
      b.setAttribute("aria-selected", active ? "true" : "false");
      b.className = active ? DRAWER_TAB_ACTIVE : DRAWER_TAB_IDLE;
    });
  };

  window.woodevToggleDrawer = function (forceOpen) {
    var drawer = document.getElementById("bottom-drawer");
    if (!drawer) return;
    var isOpen = drawer.getAttribute("data-open") === "true";
    var next = typeof forceOpen === "boolean" ? forceOpen : !isOpen;
    drawer.setAttribute("data-open", next ? "true" : "false");
    var body = document.getElementById("bottom-drawer-body");
    if (body) body.style.display = next ? "block" : "none";
    if (next && typeof window.woodevFitActiveTerminal === "function") {
      setTimeout(window.woodevFitActiveTerminal, 40);
    }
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

    function formatElapsedMs(ms) {
      if (ms < 0 || !isFinite(ms)) return "";
      if (ms < 1000) return Math.round(ms) + "ms";
      var secs = ms / 1000;
      if (secs < 60) return secs.toFixed(1) + "s";
      var mins = Math.floor(secs / 60);
      var rem = Math.floor(secs % 60);
      return mins + "m " + (rem < 10 ? "0" : "") + rem + "s";
    }

    function tickRunningStepTimers() {
      var nodes = document.querySelectorAll('[data-step-running="true"][data-step-started-at]');
      if (!nodes.length) return;
      var now = Date.now();
      nodes.forEach(function (span) {
        var started = Date.parse(span.getAttribute("data-step-started-at") || "");
        if (!isNaN(started)) {
          span.textContent = formatElapsedMs(now - started);
        }
      });
    }
    setInterval(tickRunningStepTimers, 1000);

    function refreshJobWidget(jobId) {
      if (!jobId) return;
      var selector = '[data-job-progress-id="' + jobId + '"]';
      if (!document.querySelector(selector)) return;
      if (pendingJobRefresh[jobId]) return;
      pendingJobRefresh[jobId] = setTimeout(function () {
        delete pendingJobRefresh[jobId];
        var targets = document.querySelectorAll(selector);
        if (!targets.length) return;

        fetch("/jobs/" + encodeURIComponent(jobId), {
          method: "GET",
          credentials: "same-origin",
          headers: { "HX-Request": "true" }
        })
          .then(function (resp) {
            if (!resp.ok) return null;
            return resp.text();
          })
          .then(function (html) {
            if (!html) return;
            var tpl = document.createElement("template");
            tpl.innerHTML = html.trim();
            var fresh = tpl.content.firstElementChild;
            if (!fresh) return;

            var liveTargets = document.querySelectorAll(selector);
            liveTargets.forEach(function (el) {
              if (el.outerHTML === fresh.outerHTML) return;

              // Preserve per-step <pre> scroll position (auto-tail when already at bottom).
              var scrollState = {};
              el.querySelectorAll("pre[data-step-output]").forEach(function (pre) {
                var key = pre.getAttribute("data-step-output");
                var atBottom = (pre.scrollHeight - pre.scrollTop - pre.clientHeight) <= 12;
                scrollState[key] = { top: pre.scrollTop, atBottom: atBottom };
              });

              var clone = fresh.cloneNode(true);
              el.replaceWith(clone);
              if (typeof htmx !== "undefined" && htmx.process) {
                htmx.process(clone);
              }

              clone.querySelectorAll("pre[data-step-output]").forEach(function (pre) {
                var key = pre.getAttribute("data-step-output");
                var st = scrollState[key];
                if (!st || st.atBottom) {
                  pre.scrollTop = pre.scrollHeight;
                } else {
                  pre.scrollTop = st.top;
                }
              });
            });
            tickRunningStepTimers();
          })
          .catch(function () {});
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

  // 9. Multi-Tab xterm.js Terminal Controller (TERM-02)
  var activeTerminalWorkspaces = new Map();
  var termSeq = 0;

  function xtermThemeFor(mode) {
    if (mode === "dark") {
      return {
        background: "#0f172a",
        foreground: "#f1f5f9",
        cursor: "#38bdf8",
        cursorAccent: "#0f172a",
        selectionBackground: "rgba(56, 189, 248, 0.30)",
        black: "#1e293b",
        red: "#f87171",
        green: "#4ade80",
        yellow: "#facc15",
        blue: "#60a5fa",
        magenta: "#c084fc",
        cyan: "#22d3ee",
        white: "#e2e8f0",
        brightBlack: "#475569",
        brightRed: "#fca5a5",
        brightGreen: "#86efac",
        brightYellow: "#fde047",
        brightBlue: "#93c5fd",
        brightMagenta: "#d8b4fe",
        brightCyan: "#67e8f9",
        brightWhite: "#ffffff"
      };
    }
    return {
      background: "#ffffff",
      foreground: "#0f172a",
      cursor: "#2563eb",
      cursorAccent: "#ffffff",
      selectionBackground: "rgba(37, 99, 235, 0.22)",
      black: "#0f172a",
      red: "#dc2626",
      green: "#16a34a",
      yellow: "#ca8a04",
      blue: "#2563eb",
      magenta: "#9333ea",
      cyan: "#0891b2",
      white: "#f1f5f9",
      brightBlack: "#64748b",
      brightRed: "#ef4444",
      brightGreen: "#22c55e",
      brightYellow: "#eab308",
      brightBlue: "#3b82f6",
      brightMagenta: "#a855f7",
      brightCyan: "#06b6d4",
      brightWhite: "#ffffff"
    };
  }

  function currentThemeName() {
    return document.documentElement.getAttribute("data-theme") === "dark" ? "dark" : "light";
  }

  function disposeTermTab(tab) {
    if (!tab) return;
    if (tab.ro) {
      try { tab.ro.disconnect(); } catch (_) {}
      tab.ro = null;
    }
    if (tab.ws) {
      try { tab.ws.onclose = null; tab.ws.onerror = null; tab.ws.onmessage = null; tab.ws.close(1000, "closed"); } catch (_) {}
      tab.ws = null;
    }
    if (tab.term) {
      try { tab.term.dispose(); } catch (_) {}
      tab.term = null;
    }
    if (tab.panelEl && tab.panelEl.parentNode) tab.panelEl.remove();
    if (tab.tabEl && tab.tabEl.parentNode) tab.tabEl.remove();
  }

  function cleanupDetachedTerminals() {
    activeTerminalWorkspaces.forEach(function (wsState, rootEl) {
      if (!document.body.contains(rootEl)) {
        wsState.tabs.forEach(disposeTermTab);
        wsState.tabs.clear();
        activeTerminalWorkspaces.delete(rootEl);
      }
    });
  }

  window.woodevSyncTerminalThemes = function (themeName) {
    var palette = xtermThemeFor(themeName || currentThemeName());
    activeTerminalWorkspaces.forEach(function (wsState) {
      wsState.tabs.forEach(function (tab) {
        if (tab.term) {
          tab.term.options.theme = palette;
        }
      });
    });
  };

  window.woodevFitActiveTerminal = function () {
    activeTerminalWorkspaces.forEach(function (wsState) {
      if (!wsState.activeId) return;
      var tab = wsState.tabs.get(wsState.activeId);
      if (tab && tab.fitAndResize) tab.fitAndResize();
    });
  };

  function mountTerminalWorkspace(rootEl) {
    if (!rootEl || activeTerminalWorkspaces.has(rootEl)) return;
    var tabsBar = rootEl.querySelector("[data-term-tabs]");
    var panelsBox = rootEl.querySelector("[data-term-panels]");
    var emptyEl = rootEl.querySelector("[data-term-empty]");
    var siteSelect = rootEl.querySelector("[data-term-site-select]");
    var wpHintsBar = rootEl.querySelector("[data-term-wp-hints]");
    if (!tabsBar || !panelsBox) return;

    var state = {
      tabs: new Map(),
      activeId: null
    };
    activeTerminalWorkspaces.set(rootEl, state);

    function updateEmptyAndHints() {
      if (emptyEl) {
        emptyEl.style.display = state.tabs.size === 0 ? "flex" : "none";
      }
      var activeTab = state.activeId ? state.tabs.get(state.activeId) : null;
      if (wpHintsBar) {
        if (activeTab && activeTab.mode === "wp") {
          wpHintsBar.classList.remove("hidden");
        } else {
          wpHintsBar.classList.add("hidden");
        }
      }
    }

    function setTabStatus(tab, status) {
      tab.status = status;
      if (!tab.dotEl) return;
      if (status === "connected") {
        tab.dotEl.className = "w-1.5 h-1.5 rounded-full bg-[var(--status-ok-fg)] shrink-0";
      } else if (status === "connecting") {
        tab.dotEl.className = "w-1.5 h-1.5 rounded-full bg-[var(--status-warn-fg)] animate-pulse shrink-0";
      } else {
        tab.dotEl.className = "w-1.5 h-1.5 rounded-full bg-[var(--status-err-fg)] shrink-0";
      }
    }

    function activateTab(id) {
      state.activeId = id;
      state.tabs.forEach(function (tab, tid) {
        var active = tid === id;
        tab.tabEl.setAttribute("aria-selected", active ? "true" : "false");
        tab.tabEl.className = active
          ? "inline-flex items-center gap-1.5 h-7 px-2.5 rounded text-[11.5px] font-mono bg-[var(--bg-surface)] text-[var(--text-primary)] border border-[var(--border-strong)] shrink-0"
          : "inline-flex items-center gap-1.5 h-7 px-2.5 rounded text-[11.5px] font-mono bg-transparent text-[var(--text-secondary)] hover:bg-[var(--bg-surface)]/60 border border-transparent shrink-0";
        tab.panelEl.style.display = active ? "block" : "none";
        if (active) {
          setTimeout(function () {
            if (tab.fitAndResize) tab.fitAndResize();
            if (tab.term) tab.term.focus();
          }, 20);
        }
      });
      updateEmptyAndHints();
    }

    function closeTab(id) {
      var tab = state.tabs.get(id);
      if (!tab) return;
      disposeTermTab(tab);
      state.tabs.delete(id);
      if (state.activeId === id) {
        var nextId = null;
        state.tabs.forEach(function (_, tid) { nextId = tid; });
        state.activeId = null;
        if (nextId) activateTab(nextId);
        else updateEmptyAndHints();
      } else {
        updateEmptyAndHints();
      }
    }

    function connectWS(tab) {
      if (tab.ws) {
        try { tab.ws.onclose = null; tab.ws.onerror = null; tab.ws.close(1000, "reconnect"); } catch (_) {}
      }
      setTabStatus(tab, "connecting");
      var proto = window.location.protocol === "https:" ? "wss://" : "ws://";
      var wsURL = proto + window.location.host + "/terminal/site/" + encodeURIComponent(tab.slug);
      var ws = new WebSocket(wsURL);
      ws.binaryType = "arraybuffer";
      tab.ws = ws;

      ws.onopen = function () {
        setTabStatus(tab, "connected");
        if (tab.fitAndResize) tab.fitAndResize();
        if (tab.mode === "wp" && tab.term) {
          tab.term.writeln("\x1b[36m[WooDev WP-CLI]\x1b[0m Non-root shell in /srv/sites/" + tab.slug + "/public — try: \x1b[1mwp option get home\x1b[0m");
        }
        if (tab.term) tab.term.focus();
      };

      ws.onmessage = function (evt) {
        if (!tab.term) return;
        if (evt.data instanceof ArrayBuffer) {
          tab.term.write(new Uint8Array(evt.data));
        } else if (typeof evt.data === "string") {
          tab.term.write(evt.data);
        }
      };

      ws.onerror = function () {
        setTabStatus(tab, "closed");
      };

      ws.onclose = function (evt) {
        setTabStatus(tab, "closed");
        if (tab.term) {
          var reason = evt && evt.reason ? (" (" + evt.reason + ")") : "";
          tab.term.writeln("\r\n\x1b[33m[session closed" + reason + " — click Reconnect to open a fresh shell]\x1b[0m");
        }
      };
    }

    function openTab(slug, mode) {
      if (!slug) return;
      if (typeof window.Terminal === "undefined") {
        window.woodevToast({ tone: "err", title: "Terminal unavailable", message: "xterm.js failed to load." });
        return;
      }
      var id = "term-" + (++termSeq);
      var tabBtn = document.createElement("div");
      tabBtn.setAttribute("role", "tab");
      tabBtn.setAttribute("data-term-tab-id", id);
      tabBtn.setAttribute("data-term-slug", slug);
      tabBtn.setAttribute("data-term-mode", mode || "shell");

      var dot = document.createElement("span");
      dot.className = "w-1.5 h-1.5 rounded-full bg-[var(--status-warn-fg)] shrink-0";
      var label = document.createElement("button");
      label.type = "button";
      label.className = "truncate max-w-[160px] text-left";
      label.textContent = mode === "wp" ? (slug + " · WP-CLI") : slug;
      label.addEventListener("click", function () { activateTab(id); });

      var closeBtn = document.createElement("button");
      closeBtn.type = "button";
      closeBtn.setAttribute("aria-label", "Close terminal tab " + slug);
      closeBtn.className = "ml-0.5 px-1 rounded text-[var(--text-muted)] hover:text-[var(--text-primary)]";
      closeBtn.textContent = "×";
      closeBtn.addEventListener("click", function (ev) {
        ev.stopPropagation();
        closeTab(id);
      });

      tabBtn.appendChild(dot);
      tabBtn.appendChild(label);
      tabBtn.appendChild(closeBtn);
      tabsBar.appendChild(tabBtn);

      var panel = document.createElement("div");
      panel.setAttribute("data-term-panel", id);
      panel.className = "absolute inset-0 p-1.5";
      panel.style.display = "none";
      panelsBox.appendChild(panel);

      var term = new window.Terminal({
        cursorBlink: true,
        fontSize: 12.5,
        fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace',
        scrollback: 2000,
        convertEol: false,
        theme: xtermThemeFor(currentThemeName())
      });

      var fitAddon = null;
      if (window.FitAddon && typeof window.FitAddon.FitAddon === "function") {
        fitAddon = new window.FitAddon.FitAddon();
        term.loadAddon(fitAddon);
      }

      var tab = {
        id: id,
        slug: slug,
        mode: mode || "shell",
        tabEl: tabBtn,
        dotEl: dot,
        panelEl: panel,
        term: term,
        fitAddon: fitAddon,
        ws: null,
        ro: null,
        status: "connecting",
        fitAndResize: function () {
          if (!tab.fitAddon || !tab.term || tab.panelEl.style.display === "none") return;
          try {
            tab.fitAddon.fit();
            if (tab.ws && tab.ws.readyState === WebSocket.OPEN && tab.term.cols > 0 && tab.term.rows > 0) {
              tab.ws.send(JSON.stringify({ type: "resize", cols: tab.term.cols, rows: tab.term.rows }));
            }
          } catch (_) {}
        }
      };

      // Copy (Ctrl+Shift+C) & Paste (Ctrl+Shift+V) inside xterm without sending SIGINT.
      term.attachCustomKeyEventHandler(function (ev) {
        if (ev.type === "keydown" && ev.ctrlKey && ev.shiftKey && (ev.key === "C" || ev.key === "c")) {
          var sel = term.getSelection();
          if (sel && navigator.clipboard && navigator.clipboard.writeText) {
            navigator.clipboard.writeText(sel).catch(function () {});
          }
          return false;
        }
        if (ev.type === "keydown" && ev.ctrlKey && ev.shiftKey && (ev.key === "V" || ev.key === "v")) {
          if (navigator.clipboard && navigator.clipboard.readText) {
            navigator.clipboard.readText().then(function (txt) {
              if (txt && tab.ws && tab.ws.readyState === WebSocket.OPEN) {
                tab.ws.send(txt);
              }
            }).catch(function () {});
          }
          return false;
        }
        return true;
      });

      term.onData(function (data) {
        if (tab.ws && tab.ws.readyState === WebSocket.OPEN) {
          tab.ws.send(data);
        }
      });

      state.tabs.set(id, tab);
      activateTab(id);
      term.open(panel);

      if (typeof ResizeObserver !== "undefined") {
        var ro = new ResizeObserver(function () {
          tab.fitAndResize();
        });
        ro.observe(panel);
        tab.ro = ro;
      }

      connectWS(tab);
    }

    rootEl.querySelectorAll("[data-term-open]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var mode = btn.getAttribute("data-term-open") || "shell";
        var slug = siteSelect ? siteSelect.value : rootEl.getAttribute("data-initial-slug");
        openTab(slug, mode);
      });
    });

    var copyBtn = rootEl.querySelector("[data-term-copy]");
    if (copyBtn) {
      copyBtn.addEventListener("click", function () {
        var tab = state.activeId ? state.tabs.get(state.activeId) : null;
        if (!tab || !tab.term) return;
        var sel = tab.term.getSelection();
        if (!sel) {
          window.woodevToast({ tone: "info", title: "Copy", message: "Select text in the terminal first." });
          return;
        }
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(sel).then(function () {
            window.woodevToast({ tone: "ok", title: "Copied", message: "Terminal selection copied to clipboard." });
          }).catch(function () {});
        }
      });
    }

    var pasteBtn = rootEl.querySelector("[data-term-paste]");
    if (pasteBtn) {
      pasteBtn.addEventListener("click", function () {
        var tab = state.activeId ? state.tabs.get(state.activeId) : null;
        if (!tab || !tab.ws || tab.ws.readyState !== WebSocket.OPEN) return;
        if (navigator.clipboard && navigator.clipboard.readText) {
          navigator.clipboard.readText().then(function (txt) {
            if (txt) tab.ws.send(txt);
            if (tab.term) tab.term.focus();
          }).catch(function () {});
        }
      });
    }

    var reconnectBtn = rootEl.querySelector("[data-term-reconnect]");
    if (reconnectBtn) {
      reconnectBtn.addEventListener("click", function () {
        var tab = state.activeId ? state.tabs.get(state.activeId) : null;
        if (tab) connectWS(tab);
      });
    }

    rootEl.querySelectorAll("[data-term-insert-cmd]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var cmd = btn.getAttribute("data-term-insert-cmd") || "";
        var tab = state.activeId ? state.tabs.get(state.activeId) : null;
        if (!cmd || !tab || !tab.ws || tab.ws.readyState !== WebSocket.OPEN) return;
        tab.ws.send(cmd + "\r");
        if (tab.term) tab.term.focus();
      });
    });

    // Auto-open if requested from a Site Detail "Terminal" or "WP-CLI" button.
    if (rootEl.getAttribute("data-auto-open") === "true") {
      var initSlug = rootEl.getAttribute("data-initial-slug");
      var initMode = rootEl.getAttribute("data-initial-mode") || "shell";
      if (initSlug) openTab(initSlug, initMode);
    }
  }

  function initTerminalWorkspaces() {
    cleanupDetachedTerminals();
    document.querySelectorAll('[data-terminal-workspace="true"]').forEach(mountTerminalWorkspace);
  }

  window.addEventListener("beforeunload", function () {
    activeTerminalWorkspaces.forEach(function (wsState) {
      wsState.tabs.forEach(disposeTermTab);
      wsState.tabs.clear();
    });
  });

  document.addEventListener("htmx:afterSwap", function () {
    initLogViewers();
    initTerminalWorkspaces();
  });

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", function () {
      initSSE();
      initLogViewers();
      initTerminalWorkspaces();
    });
  } else {
    initSSE();
    initLogViewers();
    initTerminalWorkspaces();
  }
})();
