// Puts the built interface where the Go server embeds it, and the license texts of its parts where the release takes them.
import { cpSync, mkdirSync, readdirSync, rmSync } from "node:fs";
import { basename } from "node:path";
import { fileURLToPath } from "node:url";
import { parts } from "./notices.mjs";

const at = (p) => fileURLToPath(new URL(p, import.meta.url)), to = at("../../internal/server/dist");
mkdirSync(to, { recursive: true });
for (const f of readdirSync(to)) if (f !== "placeholder.html" && !f.startsWith(".")) rmSync(`${to}/${f}`, { recursive: true }); // those belong to the repository
cpSync(at("../dist"), to, { recursive: true });

rmSync(at("../licenses"), { recursive: true, force: true });
for (const p of parts()) for (const f of p.texts) cpSync(f, `${at("../licenses")}/${p.name.split("/").pop()}/${basename(f)}`);
console.log("interface copied to internal/server/dist, licenses to web/licenses");
