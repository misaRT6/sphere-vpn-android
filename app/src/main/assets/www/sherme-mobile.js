// Sherme VPN Android Native Bridge (Wails v2 -> Android WebView + Go gomobile)
(function () {
  const listeners = new Map();
  const pendingCalls = new Map();
  let reqSeq = 1;

  window.__shermeEmit = function (eventName, jsonStr) {
    let data = jsonStr;
    if (typeof jsonStr === "string") {
      try {
        data = JSON.parse(jsonStr);
      } catch (_) {}
    }
    const handlers = listeners.get(eventName);
    if (handlers) {
      handlers.forEach((fn) => {
        try {
          fn(data);
        } catch (err) {
          console.error("[ShermeBridge] handler error:", eventName, err);
        }
      });
    }
  };

  window.__shermeResolve = function (callId, ok, payloadStr) {
    const entry = pendingCalls.get(callId);
    if (!entry) return;
    pendingCalls.delete(callId);
    if (!ok) {
      entry.reject(new Error(payloadStr || "RPC Error"));
      return;
    }
    if (payloadStr === undefined || payloadStr === null || payloadStr === "") {
      entry.resolve(null);
      return;
    }
    try {
      entry.resolve(JSON.parse(payloadStr));
    } catch (_) {
      entry.resolve(payloadStr);
    }
  };

  window.runtime = {
    EventsOn: function (eventName, callback) {
      if (!listeners.has(eventName)) {
        listeners.set(eventName, new Set());
      }
      listeners.get(eventName).add(callback);
      return function () {
        listeners.get(eventName)?.delete(callback);
      };
    },
    EventsOff: function (eventName) {
      listeners.delete(eventName);
    },
    EventsEmit: function (eventName, payload) {
      window.__shermeEmit(eventName, typeof payload === "string" ? payload : JSON.stringify(payload));
    },
    BrowserOpenURL: function (url) {
      if (window.ShermeNative?.openExternalUrl) {
        window.ShermeNative.openExternalUrl(String(url));
      }
    },
    Quit: function () {}
  };

  function invokeBackend(method, args) {
    return new Promise((resolve, reject) => {
      if (!window.ShermeNative || typeof window.ShermeNative.invokeAsync !== "function") {
        reject(new Error("ShermeNative bridge unavailable"));
        return;
      }
      const id = reqSeq++;
      pendingCalls.set(id, { resolve, reject });
      try {
        window.ShermeNative.invokeAsync(id, method, JSON.stringify(args || []));
      } catch (e) {
        pendingCalls.delete(id);
        reject(e);
      }
    });
  }

  window.go = {
    main: {
      App: new Proxy(
        {},
        {
          get: function (_, prop) {
            if (typeof prop !== "string") return undefined;
            return function (...args) {
              return invokeBackend(prop, args);
            };
          }
        }
      )
    }
  };

  // Нативный буфер обмена Android (работает без ограничений WebView permissions)
  const nativeClipboard = {
    readText: async function () {
      if (window.ShermeNative?.readClipboard) {
        return String(window.ShermeNative.readClipboard() || "");
      }
      return "";
    },
    writeText: async function (text) {
      if (window.ShermeNative?.writeClipboard) {
        window.ShermeNative.writeClipboard(String(text ?? ""));
      }
    }
  };
  try {
    Object.defineProperty(navigator, "clipboard", {
      get: () => nativeClipboard,
      configurable: true
    });
  } catch (_) {
    window.navigator.clipboard = nativeClipboard;
  }

  // Поддержка тапа по Telegram-спойлеру IPv4 на сенсорных экранах (показывает на 4 сек или до повторного тапа)
  let spoilerTimer = null;
  document.addEventListener(
    "touchstart",
    function (e) {
      const sp = e.target?.closest?.(".ip-spoiler");
      if (!sp) {
        document.querySelectorAll(".ip-spoiler.revealed").forEach((el) => el.classList.remove("revealed"));
        return;
      }
      e.stopPropagation();
      const willReveal = !sp.classList.contains("revealed");
      if (spoilerTimer) clearTimeout(spoilerTimer);
      if (willReveal) {
        sp.classList.add("revealed");
        spoilerTimer = setTimeout(() => sp.classList.remove("revealed"), 4500);
      } else {
        sp.classList.remove("revealed");
      }
    },
    { passive: true }
  );
})();
