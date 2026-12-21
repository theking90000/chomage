const projects = [
  {
    href: "https://kubernetes.io/",
    label: "Kubernetes",
    logo: (
      <svg aria-hidden="true" viewBox="0 0 40 40">
        <path fill="#3568e8" d="M20 0 36 8l4 17-11 14H11L0 25 4 8Z" />
        <g fill="none" stroke="#fff" strokeWidth="2.6" strokeLinecap="round">
          <circle cx="20" cy="21" r="11" />
          <circle cx="20" cy="21" r="3" />
          <path d="M20 5v13m-12-7 10 8M5 24l12-2m-4 13 6-11m8 11-6-11m14 0-12-2m9-11-10 8" />
        </g>
      </svg>
    ),
  },
  {
    href: "https://www.talos.dev/",
    label: "Talos Linux",
    logo: (
      <svg aria-hidden="true" viewBox="0 0 40 40">
        <path d="m20 1 17 10v19L20 40 3 30V11Z" fill="#141415" />
        <path
          d="m10 15 10-6 10 6M20 10v20"
          stroke="#fff"
          fill="none"
          strokeWidth="4"
        />
      </svg>
    ),
  },
  {
    href: "https://www.wireguard.com/",
    label: "WireGuard",
    logo: (
      <svg aria-hidden="true" viewBox="0 0 40 40">
        <circle cx="20" cy="20" r="19" fill="#ab2534" />
        <path
          d="M29 11C19 4 11 10 13 15c2 6 16 1 16 10 0 8-15 10-20 1 8 6 16 3 16 0 0-6-14-2-16-10C7 8 19 1 29 11"
          fill="white"
        />
        <path d="m23 8 7-1 3 9-8-4Z" fill="white" />
      </svg>
    ),
  },
  {
    href: "https://fluxcd.io/",
    label: "Flux",
    logo: (
      <svg
        aria-hidden="true"
        viewBox="0 0 40 40"
        fill="none"
        stroke="#3771f4"
        strokeWidth="4.3"
        strokeLinecap="round"
      >
        <path d="M6 17 19 4l14 14m-27 4 13 13 14-13M7 32l24-24" />
      </svg>
    ),
  },
  {
    href: "https://helm.sh/",
    label: "Helm",
    logo: (
      <svg
        aria-hidden="true"
        viewBox="0 0 40 40"
        stroke="#122668"
        strokeWidth="3.3"
        fill="none"
      >
        <circle cx="20" cy="20" r="13" />
        <path d="M20 1v38M1 20h38M7 7l26 26M7 33 33 7" />
        <circle cx="20" cy="20" r="5" fill="#fff" />
      </svg>
    ),
  },
  {
    href: "https://git-scm.com/",
    label: "Git",
    logo: (
      <svg aria-hidden="true" viewBox="0 0 40 40">
        <rect
          width="29"
          height="29"
          x="5.5"
          y="5.5"
          rx="3"
          transform="rotate(45 20 20)"
          fill="#f35129"
        />
        <path
          d="M11 8 29 26M19 16v14"
          fill="none"
          stroke="#fff"
          strokeWidth="3"
        />
        <g fill="white">
          <circle cx="19" cy="16" r="3.6" />
          <circle cx="19" cy="29" r="3.6" />
          <circle cx="28" cy="25" r="3.6" />
        </g>
      </svg>
    ),
  },
];

export function Technologies() {
  return (
    <div className="tech spread wrap">
      <span className="kicker">Built on</span>
      {projects.map(({ href, label, logo }) => (
        <a key={href} href={href}>
          <strong>
            {logo}
            {label}
          </strong>
        </a>
      ))}
    </div>
  );
}
