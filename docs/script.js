(function () {
  "use strict";

  var TITLES = {
    en: "ytdlp-go — audio & video YouTube downloader in Go",
    ru: "ytdlp-go — аудио-скачивалка с YouTube на Go"
  };

  var lang = localStorage.getItem("ab-lang") || "en";
  var langToggle = document.getElementById("langToggle");

  function applyLang(next) {
    lang = next;
    document.documentElement.lang = lang;
    document.querySelectorAll("[data-en]").forEach(function (el) {
      var value = lang === "ru" ? el.dataset.ru : el.dataset.en;
      if (value) el.textContent = value;
    });
    if (langToggle) langToggle.textContent = lang === "ru" ? "EN" : "RU";
    if (TITLES[lang]) document.title = TITLES[lang];
  }

  applyLang(lang === "ru" ? "ru" : "en");

  if (langToggle) {
    langToggle.addEventListener("click", function () {
      lang = lang === "ru" ? "en" : "ru";
      localStorage.setItem("ab-lang", lang);
      applyLang(lang);
    });
  }

  // tmux-style status bar clock
  var clock = document.getElementById("clock");
  function tick() {
    if (clock) clock.textContent = new Date().toLocaleTimeString("en-GB");
  }
  tick();
  setInterval(tick, 1000);
})();
