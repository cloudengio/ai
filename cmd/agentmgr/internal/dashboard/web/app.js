(() => {
  const state = {
    snapshot: { generatedAt: "", sessions: [], errors: [] },
    agent: "",
    surface: "",
    showEnded: false,
    startedFrom: "",
    startedTo: "",
    endedFrom: "",
    endedTo: "",
    search: ""
  };

  const bodyEl = document.getElementById("sessions-body");
  const errorsEl = document.getElementById("errors-banner");
  const dotEl = document.getElementById("conn-dot");
  const connEl = document.getElementById("conn-text");
  const updatedEl = document.getElementById("updated-at");
  const countEl = document.getElementById("session-count");

  document.getElementById("filter-agent").addEventListener("change", (e) => {
    state.agent = e.target.value;
    render();
  });
  document.getElementById("filter-surface").addEventListener("change", (e) => {
    state.surface = e.target.value;
    render();
  });
  document.getElementById("filter-show-ended").addEventListener("change", (e) => {
    state.showEnded = e.target.checked;
    render();
  });
  document.getElementById("filter-started-from").addEventListener("change", (e) => {
    state.startedFrom = e.target.value;
    render();
  });
  document.getElementById("filter-started-to").addEventListener("change", (e) => {
    state.startedTo = e.target.value;
    render();
  });
  document.getElementById("filter-ended-from").addEventListener("change", (e) => {
    state.endedFrom = e.target.value;
    render();
  });
  document.getElementById("filter-ended-to").addEventListener("change", (e) => {
    state.endedTo = e.target.value;
    render();
  });
  document.getElementById("filter-search").addEventListener("input", (e) => {
    state.search = e.target.value.trim().toLowerCase();
    render();
  });

  function formatTime(iso) {
    if (!iso) return "-";
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return iso;
    const pad = (n) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
  }

  function parseDateBound(ymd, upper) {
    if (!ymd) return null;
    const parts = ymd.split("-").map(Number);
    if (parts.length !== 3 || parts.some(Number.isNaN)) return null;
    return new Date(parts[0], parts[1] - 1, parts[2] + (upper ? 1 : 0), 0, 0, 0, 0).getTime();
  }

  function inDateRange(iso, fromMs, toMs) {
    if (fromMs === null && toMs === null) return true;
    if (!iso) return false;
    const ms = new Date(iso).getTime();
    if (Number.isNaN(ms)) return false;
    if (fromMs !== null && ms < fromMs) return false;
    if (toMs !== null && ms >= toMs) return false;
    return true;
  }

  function render() {
    const startedFromMs = parseDateBound(state.startedFrom, false);
    const startedToMs = parseDateBound(state.startedTo, true);
    const endedFromMs = parseDateBound(state.endedFrom, false);
    const endedToMs = parseDateBound(state.endedTo, true);
    const hasEndedRange = endedFromMs !== null || endedToMs !== null;
    const includeEnded = state.showEnded || hasEndedRange;

    const sessions = (state.snapshot.sessions || []).filter((s) => {
      if (state.agent && s.agent !== state.agent) return false;
      if (state.surface && s.surface !== state.surface) return false;
      if (!includeEnded && s.state === "ended") return false;
      if (!inDateRange(s.startedAt, startedFromMs, startedToMs)) return false;
      if (hasEndedRange && (s.state !== "ended" || !inDateRange(s.endedAt, endedFromMs, endedToMs))) return false;
      if (state.search) {
        const hay = `${s.workingDir || ""} ${s.lastPrompt || ""} ${s.sessionId || ""}`.toLowerCase();
        if (!hay.includes(state.search)) return false;
      }
      return true;
    });

    countEl.textContent = `${sessions.length} session${sessions.length === 1 ? "" : "s"}`;
    if (state.snapshot.generatedAt) {
      updatedEl.textContent = `Updated ${formatTime(state.snapshot.generatedAt)}`;
    }

    const errs = state.snapshot.errors || [];
    if (errs.length > 0) {
      errorsEl.textContent = errs.map((e) => `${e.source}: ${e.error}`).join(" | ");
      errorsEl.classList.add("visible");
    } else {
      errorsEl.textContent = "";
      errorsEl.classList.remove("visible");
    }

    bodyEl.textContent = "";
    if (sessions.length === 0) {
      const tr = document.createElement("tr");
      const td = document.createElement("td");
      td.colSpan = 8;
      td.className = "empty";
      td.textContent = "No matching sessions.";
      tr.appendChild(td);
      bodyEl.appendChild(tr);
      return;
    }

    for (const s of sessions) {
      const tr = document.createElement("tr");

      const tdAgent = document.createElement("td");
      tdAgent.textContent = s.agent || "-";
      tr.appendChild(tdAgent);

      const tdSurface = document.createElement("td");
      tdSurface.textContent = s.surface || "-";
      tr.appendChild(tdSurface);

      const tdState = document.createElement("td");
      const pill = document.createElement("span");
      const st = s.state || "ended";
      pill.className = `pill state-${st}`;
      pill.textContent = st;
      tdState.appendChild(pill);
      tr.appendChild(tdState);

      const tdCwd = document.createElement("td");
      tdCwd.className = "mono";
      tdCwd.textContent = s.workingDir || "-";
      tr.appendChild(tdCwd);

      const tdPrompt = document.createElement("td");
      tdPrompt.className = "prompt";
      tdPrompt.textContent = s.lastPrompt || "-";
      tr.appendChild(tdPrompt);

      const tdStarted = document.createElement("td");
      tdStarted.className = "mono";
      tdStarted.textContent = formatTime(s.startedAt);
      tr.appendChild(tdStarted);

      const tdEnded = document.createElement("td");
      tdEnded.className = "mono";
      tdEnded.textContent = s.state === "ended" ? formatTime(s.endedAt) : "-";
      tr.appendChild(tdEnded);

      const tdTime = document.createElement("td");
      tdTime.className = "mono";
      tdTime.textContent = formatTime(s.lastPromptTime);
      tr.appendChild(tdTime);

      bodyEl.appendChild(tr);
    }
  }

  function applySnapshot(snap) {
    state.snapshot = snap || { generatedAt: "", sessions: [], errors: [] };
    render();
  }

  async function loadInitial() {
    try {
      const resp = await fetch("/api/sessions", { credentials: "same-origin" });
      if (resp.ok) {
        applySnapshot(await resp.json());
      }
    } catch (_) {
      // EventSource will retry.
    }
  }

  function connectEvents() {
    const es = new EventSource("/api/events", { withCredentials: true });
    es.addEventListener("open", () => {
      dotEl.className = "dot live";
      connEl.textContent = "Live";
    });
    es.addEventListener("sessions", (e) => {
      dotEl.className = "dot live";
      connEl.textContent = "Live";
      try {
        applySnapshot(JSON.parse(e.data));
      } catch (_) {}
    });
    es.addEventListener("error", () => {
      dotEl.className = "dot reconnecting";
      connEl.textContent = "Reconnecting...";
    });
  }

  loadInitial();
  connectEvents();
})();
