import { useEffect, useRef, useState, type RefObject } from "react";
import { api, type Ask } from "../api.ts";
import { useApp, useLoad, type useAction } from "../hooks.ts";
import Icon from "./Icon.tsx";

/** The button that opens the window of the system, and what to say while it is open. Nothing where no window can open. After a
 *  choice, the button of the next step takes the focus. */
export function useBrowse(what: Ask["what"], start: string, act: ReturnType<typeof useAction>, next: RefObject<HTMLButtonElement | null>, onPick: (path: string) => void) {
  const { i18n: { t } } = useApp();
  const can = useLoad(api.canPick).data?.can;
  const [open, setOpen] = useState(false);
  const page = useRef<AbortController>(undefined);
  useEffect(() => () => page.current?.abort(), []); // the program closes the window when the page leaves
  const pick = async () => {
    const mine = (page.current = new AbortController());
    let path = "";
    setOpen(true);
    await act.run(async () => { path = await api.pick({ what, start: start.trim(), title: t(`pick.title.${what}`) }, mine.signal); if (path) onPick(path); });
    setOpen(false);
    if (path) setTimeout(() => next.current?.focus());
  };
  if (!can) return { button: null, note: null };
  return {
    button: <button type="button" className="btn" disabled={act.busy || open} onClick={pick}><Icon name="folder" size={16} />{t(open ? "pick.busy" : "pick.browse")}</button>,
    note: <p role="status" className="small mute">{open && t("pick.wait")}</p>,
  };
}
