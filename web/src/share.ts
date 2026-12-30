import type { Share } from "./api.ts";

const MAX = 6000; // as internal/share: GitHub refuses a longer address

/** The address of the form, with the text as the user left it. The field to fill is the longest one: the program may have cut it. */
export function shareURL(share: Share, text: string): string {
  if (text === share.text) return share.url;
  const u = new URL(share.url), [field] = [...u.searchParams].reduce((a, b) => (b[1].length > a[1].length ? b : a), ["", ""]);
  if (!field) return share.url;
  u.searchParams.set(field, text);
  for (let kept = text; u.href.length > MAX && kept; ) {
    kept = kept.slice(0, Math.floor(kept.length * 0.9));
    u.searchParams.set(field, `${kept}\n…`);
  }
  return u.href;
}
