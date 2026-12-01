import React from "react";
import ReactDOM from "react-dom/client";
import { flushSync } from "react-dom";
import "./index.css";
import { App } from "./App";

// The first render runs before the page's load event, so a keyboard user's
// first Tab already lands on the panel's controls, not on an empty page.
const root = ReactDOM.createRoot(document.getElementById("root")!);
flushSync(() => {
  root.render(
    <React.StrictMode>
      <App />
    </React.StrictMode>,
  );
});
