// One set, drawn in a grid of 24 with a stroke of 1.8 and round ends.
const PATHS = {
  chat: "M4 6.5A2.5 2.5 0 016.5 4h11A2.5 2.5 0 0120 6.5v7a2.5 2.5 0 01-2.5 2.5H11l-4.5 4v-4A2.5 2.5 0 014 13.5zM8 8.5h8M8 11.5h5",
  folder: "M3.5 6.5h6l2 2.5h9v10h-17z",
  documents: "M7 3.5h7l4 4v13H7zM14 3.5v4h4M10 12h5M10 15.5h5",
  code: "M8.5 7L3.5 12l5 5M15.5 7l5 5-5 5M13.5 5l-3 14",
  tools: "M5 5h5v5H5zM14 14h5v5h-5zM10 7.5h4a2.5 2.5 0 012.5 2.5v4M7.5 10v4a2.5 2.5 0 002.5 2.5h4",
  reason: "M9 18h6M10 21h4M8.5 15.5C7 14.3 6 12.6 6 10.5a6 6 0 0112 0c0 2.1-1 3.8-2.5 5z",
  check: "M5 12.5l4.5 4.5L19 7.5",
  alert: "M12 8v5m0 3.5v.01M10.3 4.2L2.9 17a2 2 0 001.7 3h14.8a2 2 0 001.7-3L13.7 4.2a2 2 0 00-3.4 0z",
  cross: "M6 6l12 12M18 6L6 18",
  dash: "M6 12h12",
  plus: "M12 5v14M5 12h14",
  download: "M12 4v11m0 0l-4.5-4.5M12 15l4.5-4.5M5 19h14",
  play: "M8 5l10 7-10 7z",
  stop: "M7 7h10v10H7z",
  copy: "M9 9h10v11H9zM15 9V4H5v11h4",
  link: "M14 5h5v5M19 5l-8 8M17 14v5H5V7h5",
  shortcut: "M4 5h16v11H4zM9 20h6M12 16v4",
  reload: "M19 8a8 8 0 10.8 6M19.5 4v4.5H15",
  sliders: "M4 7h9m4 0h3M4 17h3m4 0h9M15 4.8v4.4M9 14.8v4.4",
  home: "M4 11l8-7 8 7M6 9.5V20h12V9.5M10 20v-6h4v6",
  trash: "M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v6M14 11v6",
  back: "M14 6l-6 6 6 6",
  next: "M10 6l6 6-6 6",
  power: "M12 4v8M7 7a7 7 0 1010 0",
  share: "M12 15V4m0 0L8 8m4-4l4 4M5 13v7h14v-7",
  table: "M4 5h16v14H4zM4 10h16M10 10v9",
  moon: "M19 14.5A8 8 0 019.5 5a7.5 7.5 0 109.5 9.5z",
} as const;
export type IconName = keyof typeof PATHS;

export default function Icon({ name, size = 18 }: { name: IconName; size?: number }) {
  return (
    <svg className="icon" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d={PATHS[name]} />
    </svg>
  );
}

/** The mark: the O of a gauge, its needle a talon. */
export function Logo({ size = 28 }: { size?: number }) {
  return (
    <svg className="logo" width={size} height={size} viewBox="0 0 32 32" aria-hidden="true">
      <path className="logo-ring" d="M7.2 24.8a12 12 0 1117.6 0" fill="none" strokeWidth="3.6" strokeLinecap="round" />
      <path className="logo-claw" d="M24.6 7.6C15.5 8.6 10.6 13.6 10.9 20.4c.1 3 2.3 5.2 5.1 5.2 2.9 0 5.1-2.2 5.1-5 0-1.900-.9-3.300-2.300-4.200.4-3.300 2.300-6.200 5.800-8.800z" />
    </svg>
  );
}
