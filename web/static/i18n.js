// UI localization: language resolution, lookup, interpolation, and DOM hooks.

(function (global) {
  "use strict";

  const FALLBACK_LANG = "en";
  const STORAGE_KEY = "lang";
  let clickBound = false;

  function supportedLang(tag) {
    if (typeof tag !== "string") return null;
    const primary = tag.toLowerCase().split("-")[0];
    return primary === "ru" || primary === "en" ? primary : null;
  }

  function readStoredLang() {
    try {
      const value = global.localStorage.getItem(STORAGE_KEY);
      return value === "ru" || value === "en" ? value : null;
    } catch {
      return null;
    }
  }

  function detectLang() {
    const stored = readStoredLang();
    if (stored !== null) return stored;

    let tags = [];
    if (
      Array.isArray(global.navigator.languages) &&
      global.navigator.languages.length > 0
    ) {
      tags = global.navigator.languages;
    } else if (typeof global.navigator.language === "string") {
      tags = [global.navigator.language];
    }

    for (const tag of tags) {
      const lang = supportedLang(tag);
      if (lang !== null) return lang;
    }
    return FALLBACK_LANG;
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
    const scope =
      root !== null && typeof root === "object" && typeof root.querySelectorAll === "function"
        ? root
        : document;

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
    try {
      global.localStorage.setItem(STORAGE_KEY, lang);
    } catch {
      // Storage may be blocked; the choice still applies to this page.
    }
    I18N.lang = lang;
    document.documentElement.lang = lang;
    apply(document);
    document.dispatchEvent(new CustomEvent("i18n:change"));
  }

  function bindLanguageSwitch() {
    if (clickBound) return;
    clickBound = true;
    document.addEventListener("click", (event) => {
      const target = event.target;
      if (!(target instanceof Element)) return;
      const button = target.closest("[data-lang]");
      if (button === null) return;
      setLang(button.getAttribute("data-lang"));
    });
  }

  const I18N = {
    lang: detectLang(),
    t,
    setLang,
    apply,
  };

  global.I18N = I18N;
  document.documentElement.lang = I18N.lang;
  bindLanguageSwitch();
})(window);
