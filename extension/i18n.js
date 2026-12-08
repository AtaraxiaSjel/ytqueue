// Extension localization: language resolution, lookup, interpolation, and DOM hooks.

(function (global) {
  "use strict";

  const FALLBACK_LANG = "en";
  const STORAGE_KEY = "lang";

  function supportedLang(tag) {
    if (typeof tag !== "string") return null;
    const primary = tag.toLowerCase().split("-")[0];
    return primary === "ru" || primary === "en" ? primary : null;
  }

  function lookup(lang, key) {
    const catalog = I18N[lang];
    if (
      catalog !== null &&
      typeof catalog === "object" &&
      Object.prototype.hasOwnProperty.call(catalog, key)
    ) {
      const value = catalog[key];
      if (typeof value === "string") return value;
    }
    return null;
  }

  function interpolate(template, params) {
    if (params === null || typeof params !== "object") return template;
    return template.replace(/\{([^{}]+)\}/g, (match, name) => {
      return Object.prototype.hasOwnProperty.call(params, name)
        ? String(params[name])
        : match;
    });
  }

  function t(key, params) {
    if (typeof key !== "string") return key;

    if (
      params !== null &&
      typeof params === "object" &&
      typeof params.count === "number" &&
      Number.isFinite(params.count) &&
      typeof Intl === "object" &&
      typeof Intl.PluralRules === "function"
    ) {
      try {
        const category = new Intl.PluralRules(I18N.lang).select(params.count);
        const plural = lookup(I18N.lang, `${key}.${category}`);
        if (plural !== null) return interpolate(plural, params);
      } catch {
        // Unsupported locale data: fall through to the base key.
      }
    }

    let value = lookup(I18N.lang, key);
    if (value === null) value = lookup(FALLBACK_LANG, key);
    return value === null ? key : interpolate(value, params);
  }

  function apply(root) {
    if (typeof global.document === "undefined" || global.document === null) {
      return;
    }

    const scope =
      root !== null && typeof root === "object" && typeof root.querySelectorAll === "function"
        ? root
        : global.document;

    scope.querySelectorAll("[data-i18n]").forEach((element) => {
      element.textContent = t(element.getAttribute("data-i18n"));
    });
    scope.querySelectorAll("[data-i18n-label]").forEach((element) => {
      element.setAttribute("aria-label", t(element.getAttribute("data-i18n-label")));
    });
    scope.querySelectorAll("[data-lang]").forEach((element) => {
      element.setAttribute(
        "aria-pressed",
        element.getAttribute("data-lang") === I18N.lang ? "true" : "false",
      );
    });
  }

  function setLang(lang) {
    if (lang !== "ru" && lang !== "en") return;
    I18N.lang = lang;

    const doc = typeof global.document === "undefined" ? null : global.document;
    if (doc === null || doc.documentElement === null) {
      return;
    }
    doc.documentElement.lang = lang;
    apply(doc);
    if (typeof global.CustomEvent === "function") {
      doc.dispatchEvent(new global.CustomEvent("i18n:change"));
    }
  }

  async function init() {
    let storedLang = null;
    try {
      const stored = await global.browser.storage.local.get(STORAGE_KEY);
      if (stored !== null && typeof stored === "object") {
        const value = stored[STORAGE_KEY];
        if (value === "ru" || value === "en") storedLang = value;
      }
    } catch {
      // Storage can be unavailable during a cold wake; fall back below.
    }

    let lang = storedLang;
    if (lang === null) {
      try {
        lang = supportedLang(global.browser.i18n.getUILanguage());
      } catch {
        lang = null;
      }
    }
    if (lang === null) lang = FALLBACK_LANG;

    I18N.lang = lang;
    const doc = typeof global.document === "undefined" ? null : global.document;
    if (doc !== null && doc.documentElement !== null) {
      doc.documentElement.lang = lang;
      apply(doc);
    }
    return lang;
  }

  const I18N = {
    lang: FALLBACK_LANG,
    t,
    setLang,
    apply,
    init,
  };

  global.I18N = I18N;
})(globalThis);
