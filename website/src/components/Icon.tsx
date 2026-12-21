const icons = {
  git: {
    viewBox: "0 0 24 24",
    shape: (
      <>
        <path
          stroke="none"
          fill="currentColor"
          d="M12 .7a11.6 11.6 0 0 0-3.67 22.6c.58.1.79-.25.79-.56v-2.22c-3.23.7-3.91-1.37-3.91-1.37-.52-1.34-1.29-1.69-1.29-1.69-1.05-.72.08-.71.08-.71 1.17.08 1.78 1.19 1.78 1.19 1.04 1.78 2.71 1.27 3.38.97.1-.75.4-1.26.74-1.55-2.58-.3-5.29-1.29-5.29-5.74 0-1.27.45-2.31 1.19-3.12-.12-.29-.52-1.48.11-3.08 0 0 .98-.31 3.2 1.19a11 11 0 0 1 5.81 0c2.22-1.5 3.19-1.19 3.19-1.19.64 1.6.24 2.79.12 3.08a4.49 4.49 0 0 1 1.19 3.12c0 4.46-2.72 5.43-5.3 5.72.42.36.79 1.07.79 2.16v3.24c0 .31.21.67.8.56A11.6 11.6 0 0 0 12 .7Z"
        />
      </>
    ),
  },
  out: {
    viewBox: "0 0 24 24",
    shape: (
      <>
        <path d="M5 19 19 5M6 5h13v13" />
      </>
    ),
  },
  down: {
    viewBox: "0 0 24 24",
    shape: (
      <>
        <path d="M12 3v18m-8-8 8 8 8-8" />
      </>
    ),
  },
  arr: {
    viewBox: "0 0 24 24",
    shape: (
      <>
        <path d="M3 12h18m-8-8 8 8-8 8" />
      </>
    ),
  },
  play: {
    viewBox: "0 0 18 20",
    shape: (
      <>
        <path d="M2 3Q2 0 5 1.5L16 8Q19 10 16 12L5 18.5Q2 20 2 17Z" />
      </>
    ),
  },
  pause: {
    viewBox: "0 0 24 24",
    shape: (
      <>
        <path strokeWidth="4" d="M8 5v14m8-14v14" />
      </>
    ),
  },
  close: {
    viewBox: "0 0 24 24",
    shape: (
      <>
        <path d="m6 6 12 12M6 18 18 6" />
      </>
    ),
  },
  "i-copy": {
    viewBox: "0 0 24 24",
    shape: (
      <>
        <rect x="8" y="8" width="13" height="13" rx="3" />
        <path d="M4 16q-1 0-1-3V6q0-3 3-3h8q2 0 2 2" />
      </>
    ),
  },
  box: {
    viewBox: "0 0 24 24",
    shape: (
      <>
        <path d="m12 2 9 5v10l-9 5-9-5V7zM3 7l9 5 9-5M12 12v10m-5-17 9 5" />
      </>
    ),
  },
  "i-loop": {
    viewBox: "0 0 24 24",
    shape: (
      <>
        <path d="M3 12A9 9 0 0 1 19 6l2 3M21 3v6h-6m6 3a9 9 0 0 1-16 6l-2-3m0 6v-6h6" />
      </>
    ),
  },
  key: {
    viewBox: "0 0 24 24",
    shape: (
      <>
        <path d="M10 10a6 6 0 1 1 4 4l-3 3H8v3H5v2H2v-4z" />
        <circle cx="17" cy="7" r="1" />
      </>
    ),
  },
  branch: {
    viewBox: "0 0 24 24",
    shape: (
      <>
        <circle cx="6" cy="5" r="3" />
        <circle cx="18" cy="5" r="3" />
        <circle cx="6" cy="19" r="3" />
        <path d="M6 8v8m12-8c0 7-12 2-12 8" />
      </>
    ),
  },
  cloud: {
    viewBox: "0 0 24 24",
    shape: (
      <>
        <path d="M7 18a5 5 0 0 1-1-10 7 7 0 0 1 13 2 4 4 0 0 1-1 8Z" />
      </>
    ),
  },
  server: {
    viewBox: "0 0 24 24",
    shape: (
      <>
        <rect x="2" y="3" width="20" height="7" rx="2" />
        <rect x="2" y="14" width="20" height="7" rx="2" />
        <path d="M6 6.5h2m-2 11h2" />
      </>
    ),
  },
  mark: {
    viewBox: "0 0 40 40",
    shape: (
      <>
        <g fill="currentColor">
          <path d="M2 10 18 2q2-1 4 0l16 8-18 9zM2 15l18 9 18-9v7l-18 9-18-9zM2 27l18 9 18-9v4l-18 9-18-9Z" />
        </g>
      </>
    ),
  },
  star: {
    viewBox: "0 0 28 28",
    shape: (
      <>
        <path
          d="M14 0v28M0 14h28M7 2l14 24M2 7l24 14M2 21 26 7M7 26 21 2"
          stroke="currentColor"
          strokeWidth="3.3"
        />
      </>
    ),
  },
  check: {
    viewBox: "0 0 24 24",
    shape: (
      <>
        <path d="m4 12 5 5L20 6" />
      </>
    ),
  },
} as const;
export type IconName = keyof typeof icons;
export function Icon({
  name,
  className = "i",
}: {
  name: IconName;
  className?: string;
}) {
  const { viewBox, shape } = icons[name];
  return (
    <svg aria-hidden="true" className={className} viewBox={viewBox}>
      {shape}
    </svg>
  );
}
