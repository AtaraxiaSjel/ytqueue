"use strict";

const DEFAULT_SETTINGS = Object.freeze({
  serverUrl: "",
  extToken: "",
  queues: [],
  enabledQueues: []
});

const MENU_LINK_ROOT_ID = "ytq-send-link";
const MENU_PAGE_ROOT_ID = "ytq-send-page";
const MENU_PREFIX = "ytq";
const BADGE_MS = 4000;
const BADGE_OK = "#2e7d32";
const BADGE_ERROR = "#c62828";

const YOUTUBE_HOSTS = new Set([
  "youtube.com",
  "m.youtube.com",
  "music.youtube.com",
  "youtube-nocookie.com"
]);
const VIDEO_ID_RE = /^[A-Za-z0-9_-]{11}$/;
const THUMBNAIL_RE =
  /^https?:\/\/(?:i\.ytimg\.com|img\.youtube\.com)\/(?:vi|vi_webp)\/([A-Za-z0-9_-]{11})\//;

const YOUTUBE_LINK_PATTERNS = [
  "*://youtu.be/*",
  "*://*.youtube.com/*",
  "*://*.youtube-nocookie.com/*",
  "https://i.ytimg.com/vi/*",
  "https://i.ytimg.com/vi_webp/*",
  "https://img.youtube.com/vi/*",
  "https://img.youtube.com/vi_webp/*"
];
const YOUTUBE_PAGE_PATTERNS = [
  "*://*.youtube.com/watch*",
  "*://*.youtube.com/shorts/*"
];

const MESSAGE_KEYS = {
  added: "queue.add.success",
  duplicate: "queue.add.duplicate",
  warning: "queue.add.warning",
  auth: "err.auth",
  network: "err.server_unavailable",
  timeout: "err.timeout",
  queueNotFound: "err.queue_not_found",
  mediaType: "err.format_rejected",
  invalidURL: "err.not_video",
  permission: "err.permission",
  config: "err.server_not_configured",
  badServer: "err.bad_server",
  badResponse: "err.bad_response"
};

async function loadSettings() {
  const stored = await browser.storage.local.get(DEFAULT_SETTINGS);
  const queues = Array.isArray(stored.queues)
    ? stored.queues
        .filter((queue) => queue && typeof queue.id === "string" && typeof queue.label === "string")
        .map((queue) => ({
          id: queue.id,
          label: queue.label,
          pending: Number.isInteger(queue.pending) ? queue.pending : 0,
          recent: Number.isInteger(queue.recent) ? queue.recent : 0
        }))
    : [];
  return {
    serverUrl:
      typeof stored.serverUrl === "string" ? stored.serverUrl.trim().replace(/\/+$/, "") : "",
    extToken: typeof stored.extToken === "string" ? stored.extToken.trim() : "",
    queues,
    enabledQueues: Array.isArray(stored.enabledQueues)
      ? stored.enabledQueues.filter((id) => typeof id === "string")
      : []
  };
}

function parseMenuId(menuItemId) {
  if (typeof menuItemId !== "string") {
    return null;
  }
  const parts = menuItemId.split(":");
  if (parts.length !== 3 || parts[0] !== MENU_PREFIX) {
    return null;
  }
  if (parts[2] !== "link" && parts[2] !== "page") {
    return null;
  }
  return { queueId: parts[1], kind: parts[2] };
}

function parseYouTubeVideoId(raw) {
  if (typeof raw !== "string" || raw === "") {
    return null;
  }
  let url;
  try {
    url = new URL(raw);
  } catch {
    return null;
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") {
    return null;
  }
  const host = url.hostname.toLowerCase().replace(/^www\./, "");
  const segments = url.pathname.replace(/^\//, "").split("/");
  let id = "";
  if (host === "youtu.be") {
    if (segments.length !== 1) {
      return null;
    }
    id = segments[0];
  } else if (YOUTUBE_HOSTS.has(host)) {
    if (segments[0] === "watch" && segments.length === 1) {
      id = url.searchParams.get("v") || "";
    } else if (
      (segments[0] === "shorts" ||
        segments[0] === "embed" ||
        segments[0] === "live" ||
        segments[0] === "v") &&
      segments.length === 2
    ) {
      id = segments[1];
    } else {
      return null;
    }
  } else {
    return null;
  }
  return VIDEO_ID_RE.test(id) ? id : null;
}

function thumbnailVideoId(raw) {
  if (typeof raw !== "string") {
    return null;
  }
  const match = THUMBNAIL_RE.exec(raw);
  return match ? match[1] : null;
}

function menuURL(info, kind) {
  if (kind === "page") {
    return typeof info.pageUrl === "string" ? info.pageUrl : "";
  }
  if (parseYouTubeVideoId(info.linkUrl)) {
    return info.linkUrl;
  }
  const thumbnailId = thumbnailVideoId(info.srcUrl);
  if (thumbnailId) {
    return `https://www.youtube.com/watch?v=${thumbnailId}`;
  }
  if (typeof info.linkUrl === "string" && info.linkUrl !== "") {
    return info.linkUrl;
  }
  if (typeof info.srcUrl === "string" && info.srcUrl !== "") {
    return info.srcUrl;
  }
  return "";
}

let menuRebuild = Promise.resolve();

function scheduleMenuRebuild() {
  menuRebuild = menuRebuild.then(rebuildMenus, rebuildMenus);
  return menuRebuild;
}

async function rebuildMenus() {
  await I18N.init();
  await browser.contextMenus.removeAll();
  const settings = await loadSettings();
  const enabled = new Set(settings.enabledQueues);
  const queues = settings.queues.filter((queue) => enabled.has(queue.id));
  if (queues.length === 0) {
    return;
  }
  browser.contextMenus.create({
    id: MENU_LINK_ROOT_ID,
    title: I18N.t("app.send_to_queue"),
    contexts: ["link", "image"],
    targetUrlPatterns: YOUTUBE_LINK_PATTERNS
  });
  browser.contextMenus.create({
    id: MENU_PAGE_ROOT_ID,
    title: I18N.t("app.send_to_queue"),
    contexts: ["page"],
    documentUrlPatterns: YOUTUBE_PAGE_PATTERNS
  });
  for (const queue of queues) {
    browser.contextMenus.create({
      id: `${MENU_PREFIX}:${queue.id}:link`,
      parentId: MENU_LINK_ROOT_ID,
      title: queue.label,
      contexts: ["link", "image"],
      targetUrlPatterns: YOUTUBE_LINK_PATTERNS
    });
    browser.contextMenus.create({
      id: `${MENU_PREFIX}:${queue.id}:page`,
      parentId: MENU_PAGE_ROOT_ID,
      title: queue.label,
      contexts: ["page"],
      documentUrlPatterns: YOUTUBE_PAGE_PATTERNS
    });
  }
}

let badgeTimer = null;

function setBadge(text, color) {
  if (badgeTimer !== null) {
    clearTimeout(badgeTimer);
    badgeTimer = null;
  }
  void browser.action.setBadgeBackgroundColor({ color });
  void browser.action.setBadgeText({ text });
  if (text !== "") {
    badgeTimer = setTimeout(() => {
      badgeTimer = null;
      void browser.action.setBadgeText({ text: "" });
    }, BADGE_MS);
  }
}

async function clearBadge() {
  if (badgeTimer !== null) {
    clearTimeout(badgeTimer);
    badgeTimer = null;
  }
  await browser.action.setBadgeText({ text: "" });
}

function notifyResult(queueLabel, message) {
  const key = queueLabel ? "notify.added" : "notify.added_no_queue";
  void browser.notifications
    .create(`ytq-result-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`, {
      type: "basic",
      iconUrl: browser.runtime.getURL("icons/128.png"),
      title: "YouTube Queue",
      message: I18N.t(key, { queue: queueLabel, message })
    })
    .catch(() => {});
}

function showBadge(result) {
  if (result.ok) {
    setBadge("✓", BADGE_OK);
  } else if (result.kind === "auth") {
    setBadge("AUTH", BADGE_ERROR);
  } else {
    setBadge("!", BADGE_ERROR);
  }
}

function showFeedback(result, queueId, settings, notify) {
  showBadge(result);
  if (!notify) {
    return;
  }
  const queue = settings.queues.find((candidate) => candidate.id === queueId);
  notifyResult(queue ? queue.label : queueId, result.message);
}

function failure(kind, message, extra = {}) {
  return { ok: false, kind, message, ...extra };
}

// Firefox match patterns do not carry ports; a host-only pattern covers every
// port, so the manifest's broad grant still maps to the configured server.
async function hasServerPermission(server) {
  const pattern = `${server.protocol}//${server.hostname}/*`;
  try {
    return await browser.permissions.contains({ origins: [pattern] });
  } catch {
    try {
      return await browser.permissions.contains({ origins: ["*://*/*"] });
    } catch {
      return false;
    }
  }
}

function resolveServer(settings) {
  if (settings.serverUrl === "") {
    return { error: failure("config", I18N.t(MESSAGE_KEYS.config)) };
  }
  let server;
  try {
    server = new URL(settings.serverUrl);
  } catch {
    return { error: failure("config", I18N.t(MESSAGE_KEYS.badServer)) };
  }
  if (server.protocol !== "http:" && server.protocol !== "https:") {
    return { error: failure("config", I18N.t(MESSAGE_KEYS.badServer)) };
  }
  return { server };
}

function isAuthResponse(response) {
  return (
    response.type === "opaqueredirect" ||
    response.status === 0 ||
    response.status === 401 ||
    response.status === 403
  );
}

function requestFailure(error) {
  const timedOut = Boolean(error) && error.name === "AbortError";
  return failure(
    "network",
    I18N.t(timedOut ? MESSAGE_KEYS.timeout : MESSAGE_KEYS.network)
  );
}

function statusFailure(status) {
  switch (status) {
    case 404:
      return failure("queue", I18N.t(MESSAGE_KEYS.queueNotFound), { status });
    case 415:
      return failure("media", I18N.t(MESSAGE_KEYS.mediaType), { status });
    case 422:
      return failure("invalid", I18N.t(MESSAGE_KEYS.invalidURL), { status });
    default:
      if (status >= 500) {
        return failure("server", I18N.t(MESSAGE_KEYS.network), { status });
      }
      return failure(
        "server",
        I18N.t("err.server_status", { status }),
        { status }
      );
  }
}

function normalizeQueues(value) {
  if (!Array.isArray(value)) {
    return [];
  }
  return value
    .filter((queue) => queue && typeof queue.id === "string" && typeof queue.label === "string")
    .map((queue) => ({
      id: queue.id,
      label: queue.label,
      pending: Number.isInteger(queue.pending) ? queue.pending : 0,
      recent: Number.isInteger(queue.recent) ? queue.recent : 0
    }));
}

async function performSend(queueId, url, settings) {
  const { server, error } = resolveServer(settings);
  if (error) {
    return error;
  }
  if (!(await hasServerPermission(server))) {
    return failure("permission", I18N.t(MESSAGE_KEYS.permission));
  }

  const headers = { "Content-Type": "application/json" };
  if (settings.extToken !== "") {
    headers["X-Ext-Token"] = settings.extToken;
  }
  const endpoint = `${settings.serverUrl}/api/ext/queues/${encodeURIComponent(queueId)}/items`;

  let response;
  try {
    response = await fetch(endpoint, {
      method: "POST",
      headers,
      body: JSON.stringify({ url }),
      credentials: "omit",
      redirect: "manual",
      signal: AbortSignal.timeout(10000)
    });
  } catch (error) {
    return requestFailure(error);
  }

  if (isAuthResponse(response)) {
    return failure("auth", I18N.t(MESSAGE_KEYS.auth), { status: response.status });
  }

  if (response.status === 200 || response.status === 201) {
    let body;
    try {
      body = await response.json();
    } catch {
      return failure("server", I18N.t(MESSAGE_KEYS.badResponse), {
        status: response.status
      });
    }
    const duplicate = Boolean(body && body.duplicate === true);
    const warning = body && typeof body.warning === "string" ? body.warning : null;
    return {
      ok: true,
      status: response.status,
      item: body ? body.item : null,
      duplicate,
      reactivated: Boolean(body && body.reactivated === true),
      warning,
      message: duplicate
        ? I18N.t(MESSAGE_KEYS.duplicate)
        : warning
          ? I18N.t(MESSAGE_KEYS.warning)
          : I18N.t(MESSAGE_KEYS.added)
    };
  }

  return statusFailure(response.status);
}

async function performQueues(settings) {
  const { server, error } = resolveServer(settings);
  if (error) {
    return error;
  }
  if (!(await hasServerPermission(server))) {
    return failure("permission", I18N.t(MESSAGE_KEYS.permission));
  }

  const headers = {};
  if (settings.extToken !== "") {
    headers["X-Ext-Token"] = settings.extToken;
  }

  let response;
  try {
    response = await fetch(`${settings.serverUrl}/api/ext/queues`, {
      method: "GET",
      headers,
      credentials: "omit",
      redirect: "manual",
      signal: AbortSignal.timeout(10000)
    });
  } catch (error) {
    return requestFailure(error);
  }

  if (isAuthResponse(response)) {
    return failure("auth", I18N.t(MESSAGE_KEYS.auth), { status: response.status });
  }
  if (response.status !== 200) {
    return statusFailure(response.status);
  }

  let body;
  try {
    body = await response.json();
  } catch {
    return failure("server", I18N.t(MESSAGE_KEYS.badResponse), {
      status: response.status
    });
  }
  return { ok: true, queues: normalizeQueues(body ? body.queues : null) };
}

async function sendToQueue(queueId, url, { notify = false } = {}) {
  await I18N.init();
  const settings = await loadSettings();
  const result = await performSend(queueId, url, settings);
  showFeedback(result, queueId, settings, notify);
  return result;
}

async function handleMenuClick(info) {
  const target = parseMenuId(info.menuItemId);
  if (!target) {
    return undefined;
  }
  const url = menuURL(info, target.kind);
  if (url === "") {
    return undefined;
  }
  return sendToQueue(target.queueId, url, { notify: true });
}

browser.runtime.onInstalled.addListener(async () => {
  await clearBadge();
  await scheduleMenuRebuild();
});

browser.runtime.onStartup.addListener(async () => {
  await clearBadge();
  await scheduleMenuRebuild();
});

browser.storage.onChanged.addListener((changes, area) => {
  if (area !== "local") {
    return undefined;
  }
  const relevant = ["serverUrl", "extToken", "queues", "enabledQueues", "lang"];
  if (!relevant.some((key) => key in changes)) {
    return undefined;
  }
  return scheduleMenuRebuild();
});

browser.contextMenus.onClicked.addListener(handleMenuClick);

browser.runtime.onMessage.addListener((message) => {
  if (!message || typeof message !== "object") {
    return undefined;
  }
  if (message.type === "send") {
    const queueId = typeof message.queueId === "string" ? message.queueId : "";
    const url = typeof message.url === "string" ? message.url : "";
    return sendToQueue(queueId, url, { notify: false });
  }
  if (message.type === "getQueues") {
    return loadSettings().then(async (settings) => {
      await I18N.init();
      const result = await performQueues(settings);
      if (!result.ok) {
        showBadge(result);
      }
      return result;
    });
  }
  if (message.type === "clearBadge") {
    return clearBadge().then(() => ({ ok: true }));
  }
  return undefined;
});
