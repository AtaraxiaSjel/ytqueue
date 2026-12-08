// YouTube iframe player: click-to-play, ENDED bookkeeping, failure panels.

import { apiFetch, onSnapshot, select, state, t } from "./app.js";

const AUTOPLAY_CHECK_MS = 1_000;
const VIDEO_ID_PATTERN = /^[A-Za-z0-9_-]{11}$/;

const WATCH_KEY = "item.watch";
const WATCH_NEXT_KEY = "item.watch_next";

const PLAYER_ERROR_KEYS = {
  2: "item.error.unplayable",
  5: "item.error.playback",
  100: "item.error.removed",
  101: "item.error.embed_forbidden",
  150: "item.error.embed_forbidden",
};

const area = document.querySelector("#player-area");
const placeholder = area.querySelector(".player-placeholder");
const queueList = document.querySelector("#queue-list");
const recentList = document.querySelector("#recent-list");
const statusMessage = document.querySelector("#add-msg");

const overlay = document.createElement("div");
overlay.className = "player-overlay";
overlay.hidden = true;

const overlayThumb = document.createElement("img");
overlayThumb.className = "player-overlay-thumb";
overlayThumb.alt = "";

const overlayButton = document.createElement("button");
overlayButton.type = "button";
overlayButton.className = "player-button";
overlay.append(overlayThumb, overlayButton);

const panel = document.createElement("div");
panel.className = "player-panel";
panel.hidden = true;

const panelMessage = document.createElement("p");
const panelActions = document.createElement("div");
panelActions.className = "player-panel-actions";
panel.append(panelMessage, panelActions);

const mount = document.createElement("div");
mount.className = "player-mount";

area.append(mount, overlay, panel);

let apiPromise = null;
let ytPlayer = null;
let activeItem = null;
let overlayItem = null;
let overlayLabelKey = null;
let activePanel = null;
let watchInFlight = false;
let starting = false;
let playerReady = false;
let latestLabelKey = WATCH_KEY;
let autoplayTimer = 0;

function refreshStage() {
  const idle = overlay.hidden && panel.hidden && mount.childElementCount === 0;
  placeholder.hidden = !idle;
}

function showOverlay(item, labelKey) {
  overlayItem = item;
  overlayLabelKey = labelKey;
  overlayButton.textContent = t(labelKey);
  if (typeof item.thumbnail === "string" && item.thumbnail !== "") {
    overlayThumb.src = item.thumbnail;
    overlayThumb.hidden = false;
  } else {
    overlayThumb.removeAttribute("src");
    overlayThumb.hidden = true;
  }
  panel.hidden = true;
  overlay.hidden = false;
  refreshStage();
}

function renderPanel() {
  if (activePanel === null) return;

  panelMessage.textContent = t(activePanel.messageKey);
  panelActions.replaceChildren();

  for (const action of activePanel.actions) {
    const button = document.createElement("button");
    button.type = "button";
    button.className = action.primary
      ? "player-button"
      : "player-button player-button--ghost";
    button.textContent = t(action.labelKey);
    button.addEventListener("click", action.onClick);
    panelActions.append(button);
  }
}

function showPanel(messageKey, actions) {
  activePanel = { messageKey, actions };
  renderPanel();

  overlay.hidden = true;
  panel.hidden = false;
  refreshStage();
}

function watchedPath(item) {
  const queue = encodeURIComponent(state.queueId ?? "");
  const id = encodeURIComponent(String(item.id));
  return `/api/queues/${queue}/items/${id}/watched`;
}

function startSecondsOf(item) {
  const value = Number(item.startSeconds);
  return Number.isFinite(value) && value > 0 ? Math.floor(value) : 0;
}

function pendingItems() {
  const snapshot = state.snapshot;
  return Array.isArray(snapshot && snapshot.items) ? snapshot.items : [];
}

function destroyPlayer() {
  window.clearTimeout(autoplayTimer);
  playerReady = false;
  if (ytPlayer !== null) {
    const player = ytPlayer;
    ytPlayer = null;
    try {
      player.destroy();
    } catch {
      // The iframe can already be gone if YouTube tore it down first.
    }
  }
  mount.replaceChildren();
  refreshStage();
}

function clearPlayer() {
  destroyPlayer();
  activeItem = null;
  overlayItem = null;
  overlay.hidden = true;
  panel.hidden = true;
  refreshStage();
  selectItem(null);
}

function ensureApi() {
  if (apiPromise !== null) return apiPromise;

  apiPromise = new Promise((resolve, reject) => {
    const previous = window.onYouTubeIframeAPIReady;
    window.onYouTubeIframeAPIReady = () => {
      if (typeof previous === "function") previous();
      resolve();
    };

    const script = document.createElement("script");
    script.src = "https://www.youtube.com/iframe_api";
    script.async = true;
    script.addEventListener("error", () => {
      apiPromise = null;
      reject(new Error("iframe_api failed to load"));
    });
    document.head.append(script);
  });
  return apiPromise;
}

function scheduleAutoplayCheck(blockedKey) {
  window.clearTimeout(autoplayTimer);
  autoplayTimer = window.setTimeout(() => {
    if (ytPlayer === null) return;
    const value = ytPlayer.getPlayerState();
    if (
      value === window.YT.PlayerState.PLAYING ||
      value === window.YT.PlayerState.BUFFERING
    ) {
      return;
    }
    // Autoplay policy or a stalled frame kept the video from starting.
    showOverlay(activeItem, blockedKey);
  }, AUTOPLAY_CHECK_MS);
}

async function startPlayback(item, labelKey = WATCH_KEY) {
  if (starting) return;
  if (!item || typeof item.videoId !== "string" || !VIDEO_ID_PATTERN.test(item.videoId)) {
    showUnavailable(item);
    return;
  }

  latestLabelKey = labelKey;
  starting = true;
  try {
    await ensureApi();
  } catch {
    starting = false;
    showPanel("item.api_failed", [
      {
        labelKey: "item.retry",
        primary: true,
        onClick: () => void startPlayback(item, labelKey),
      },
    ]);
    return;
  }

  starting = false;
  overlay.hidden = true;
  panel.hidden = true;
  activeItem = item;
  refreshStage();

  if (ytPlayer === null) {
    playerReady = false;
    const target = document.createElement("div");
    mount.replaceChildren(target);
    const player = new window.YT.Player(target, {
      videoId: item.videoId,
      width: "100%",
      height: "100%",
      playerVars: {
        origin: window.location.origin,
        start: startSecondsOf(item),
      },
      events: {
        onReady: () => {
          if (player !== ytPlayer) return;
          playerReady = true;

          const current = activeItem;
          if (current !== null && current.videoId !== item.videoId) {
            player.loadVideoById({
              videoId: current.videoId,
              startSeconds: startSecondsOf(current),
            });
          }
          player.playVideo();
          scheduleAutoplayCheck(latestLabelKey);
        },
        onStateChange: (event) => {
          if (player !== ytPlayer) return;
          handleStateChange(event);
        },
        onError: (event) => {
          if (player !== ytPlayer) return;
          handlePlayerError(event);
        },
      },
    });
    ytPlayer = player;
    refreshStage();
  } else if (playerReady) {
    ytPlayer.loadVideoById({
      videoId: item.videoId,
      startSeconds: startSecondsOf(item),
    });
    scheduleAutoplayCheck(labelKey);
  }
}

function handleStateChange(event) {
  if (event.data === window.YT.PlayerState.PLAYING) {
    window.clearTimeout(autoplayTimer);
    overlay.hidden = true;
    refreshStage();
  } else if (event.data === window.YT.PlayerState.ENDED) {
    window.clearTimeout(autoplayTimer);
    handleEnded();
  }
}

function handleEnded() {
  const item = activeItem;
  if (item === null) return;
  void completeWatched(item, "ended");
}

function showUnavailable(item) {
  activeItem = item ?? null;
  const actions =
    activeItem === null
      ? []
      : [
          {
            labelKey: "item.skip",
            primary: true,
            onClick: () => void completeWatched(activeItem, "skipped"),
          },
        ];
  showPanel("item.unavailable", actions);
}

function showWatchedFailurePanel(item, reason) {
  showPanel("item.watch_failed", [
    {
      labelKey: "item.retry",
      primary: true,
      onClick: () => void completeWatched(item, reason),
    },
    {
      labelKey: "item.advance_without_saving",
      primary: false,
      onClick: () => advanceLocally(item),
    },
  ]);
}

async function completeWatched(item, reason) {
  if (watchInFlight) return;

  watchInFlight = true;
  overlay.hidden = true;
  panel.hidden = true;
  refreshStage();

  try {
    await apiFetch(watchedPath(item), {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ reason }),
    });
    await advanceAfterServerWatch(item);
  } catch (error) {
    if (error.name === "SessionExpiredError") return;
    if (error.name === "ApiError" && error.status === 404) {
      advanceLocally(item);
      return;
    }
    showWatchedFailurePanel(item, reason);
  } finally {
    watchInFlight = false;
  }
}

async function advanceAfterServerWatch(watchedItem) {
  let head = null;

  try {
    const queue = encodeURIComponent(state.queueId ?? "");
    const response = await apiFetch(`/api/queues/${queue}`);
    const snapshot = await response.json();
    const items = Array.isArray(snapshot.items) ? snapshot.items : [];
    head = items.length > 0 ? items[0] : null;
  } catch {
    // The watched POST succeeded, so a missing refresh only delays the list
    // update; pick the next known row instead of stalling the player.
    head =
      pendingItems().find((entry) => entry && entry.id !== watchedItem.id) ??
      null;
  }

  if (head === null) {
    clearPlayer();
    return;
  }

  selectItem(head);
  void startPlayback(head, WATCH_NEXT_KEY);
}

function advanceLocally(watchedItem) {
  const head =
    pendingItems().find((entry) => entry && entry.id !== watchedItem.id) ??
    null;

  if (head === null) {
    clearPlayer();
    return;
  }

  selectItem(head);
  void startPlayback(head, WATCH_NEXT_KEY);
}

function handlePlayerError(event) {
  const code = event && typeof event.data === "number" ? event.data : 0;
  const item = activeItem;
  destroyPlayer();
  showPanel(PLAYER_ERROR_KEYS[code] ?? "item.unavailable", [
    {
      labelKey: "item.skip",
      primary: true,
      onClick: () => void completeWatched(item, "skipped"),
    },
  ]);
}

function selectItem(item) {
  select(item);
}

function clearActionError() {
  if (statusMessage.dataset.state === "error") {
    statusMessage.textContent = "";
    statusMessage.dataset.state = "";
  }
}

function reportActionError(error, messageKey) {
  if (error.name === "SessionExpiredError") return;
  statusMessage.textContent =
    error.name === "ApiError" ? t(messageKey) : t("err.network");
  statusMessage.dataset.state = "error";
}

function queuePath() {
  return `/api/queues/${encodeURIComponent(state.queueId ?? "")}`;
}

function findPendingItem(id) {
  return pendingItems().find((entry) => entry && entry.id === id) ?? null;
}

async function deferItem(id) {
  if (state.expired) return;

  try {
    await apiFetch(`${queuePath()}/items/${encodeURIComponent(String(id))}/defer`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
    });
    clearActionError();
  } catch (error) {
    reportActionError(error, "item.defer_failed");
  }
}

async function skipItem(id) {
  if (state.expired) return;

  const item = findPendingItem(id);
  if (item === null) return;

  if (state.selected !== null && state.selected.id === id) {
    // Skipping the current video reuses the ENDED path: post, then advance.
    void completeWatched(item, "skipped");
    return;
  }

  try {
    await apiFetch(watchedPath(item), {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ reason: "skipped" }),
    });
    clearActionError();
  } catch (error) {
    reportActionError(error, "item.skip_failed");
  }
}

async function returnItem(id) {
  if (state.expired) return;

  try {
    await apiFetch(`${queuePath()}/items/${encodeURIComponent(String(id))}/return`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
    });
    clearActionError();
  } catch (error) {
    reportActionError(error, "item.return_failed");
  }
}

async function forgetItem(id) {
  if (state.expired) return;

  try {
    await apiFetch(`${queuePath()}/recent/${encodeURIComponent(String(id))}`, {
      method: "DELETE",
    });
    clearActionError();
  } catch (error) {
    reportActionError(error, "item.forget_failed");
  }
}

function handleRowAction(button) {
  const row = button.closest(".queue-item[data-item-id]");
  if (row === null) return;

  const id = Number(row.dataset.itemId);
  if (!Number.isInteger(id)) return;

  switch (button.dataset.action) {
    case "defer":
      void deferItem(id);
      break;
    case "skip":
      void skipItem(id);
      break;
    case "return":
      void returnItem(id);
      break;
    case "forget":
      void forgetItem(id);
      break;
  }
}

queueList.addEventListener("click", (event) => {
  const button = event.target.closest("button[data-action]");
  if (button !== null && queueList.contains(button)) {
    handleRowAction(button);
    return;
  }

  const row = event.target.closest(".queue-item[data-item-id]");
  if (row === null || !queueList.contains(row)) return;

  const item = findPendingItem(Number(row.dataset.itemId));
  if (item === null) return;

  selectItem(item);
  void startPlayback(item);
});

recentList.addEventListener("click", (event) => {
  const button = event.target.closest("button[data-action]");
  if (button !== null && recentList.contains(button)) handleRowAction(button);
});

overlayButton.addEventListener("click", () => {
  const item = overlayItem;
  if (starting || item === null) return;

  if (
    ytPlayer !== null &&
    playerReady &&
    activeItem !== null &&
    activeItem.id === item.id
  ) {
    overlay.hidden = true;
    ytPlayer.playVideo();
    scheduleAutoplayCheck(WATCH_KEY);
    return;
  }

  void startPlayback(item, WATCH_KEY);
});

document.addEventListener("i18n:change", () => {
  if (!overlay.hidden && overlayLabelKey !== null) {
    overlayButton.textContent = t(overlayLabelKey);
  }
  if (!panel.hidden) renderPanel();
});

onSnapshot((snapshot) => {
  if (state.expired || state.notFound) return;

  if (state.selected !== null) {
    // Rows are rebuilt on every snapshot; re-apply the current-item mark.
    select(state.selected);
    return;
  }

  const items = Array.isArray(snapshot.items) ? snapshot.items : [];
  if (items.length > 0) {
    selectItem(items[0]);
    showOverlay(items[0], WATCH_KEY);
  } else {
    overlayItem = null;
    overlay.hidden = true;
    refreshStage();
  }
});

refreshStage();
