import React from "react";
import ReactDOM from "react-dom/client";
import { flushSync } from "react-dom";
import "./index.css";
import { App } from "./App";
import { chooseLanguage, storedLanguage } from "@/lib/languages";

// The first render runs before the page's load event, so a keyboard user's
// first Tab already lands on the panel's controls, not on an empty page.
const root = ReactDOM.createRoot(document.getElementById("root")!);
const render = () => flushSync(() => {
  root.render(
    <React.StrictMode>
      <App />
    </React.StrictMode>,
  );
});
// English renders at once. Another language waits for its catalog, so the
// page does not show English first; without it the panel opens in English.
const language = storedLanguage();
if (language === "en") render();
else void chooseLanguage(language).catch(() => {}).finally(render);
