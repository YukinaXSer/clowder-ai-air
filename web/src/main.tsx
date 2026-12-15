import "@fontsource-variable/noto-sans-sc";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./styles/tokens.css";
import "./styles/primitives.css";
import "./styles/layout.css";
import { App } from "./App";
import "./styles/markdown.css";
import "./styles/works.css";
import "./styles/library.css";
import "./styles/usage.css";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
