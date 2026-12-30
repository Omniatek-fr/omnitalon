import { createRoot } from "react-dom/client";
import App from "./App.tsx";
import { api } from "./api.ts";
import { connect } from "./store.ts";
import "./theme.css";

// The program opens the page with a key in the fragment. It is traded for a cookie, serves once, and never stays in the address.
// After it may come the screen to show: "#t=KEY&p=/answer?id=3".
const [, token, screen] = /^#t=(\w+)(?:&p=(.+))?$/.exec(location.hash) ?? [];
if (token) history.replaceState(null, "", location.pathname + location.search + (screen ? `#${screen}` : ""));

async function open() {
  // Two tabs opened together share one key: the one that comes second is refused, and finds the cookie of the first.
  if (token) await api.session(token).catch(() => new Promise((r) => setTimeout(r, 500)));
  createRoot(document.getElementById("root")!).render(<App />);
  connect();
}
void open();
