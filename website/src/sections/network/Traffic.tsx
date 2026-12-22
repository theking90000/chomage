// Each row in packets.webp holds 21 views of the same model at 112 px per frame.
const routes = [
  { name: "homeLink", size: 78 },
  { name: "leftLink", size: 92 },
  { name: "rightLink", size: 92 },
  { name: "stranger", size: 78 },
];

export function Traffic() {
  return (
    <svg className="ports" aria-hidden="true" viewBox="0 0 1280 1024">
      <defs>
        <image
          id="pieces"
          width="2352"
          height="224"
          href="/images/network/packets.webp"
        />
      </defs>

      <g fill="none" stroke="var(--blue)" strokeWidth="8" strokeLinecap="round">
        <path id="paris-link" d="M512 180 Q282 200 268 506" />
        <path id="berlin-link" d="M768 180 Q998 200 1012 506" />
        <path d="M640 254 V642" />
      </g>

      <g className="sites">
        <image
          href="/images/network/internet.webp"
          x="462"
          y="-3"
          width="356"
          height="356"
        />
        <image
          href="/images/network/paris.webp"
          x="36"
          y="234"
          width="392"
          height="392"
        />
        <image
          href="/images/network/berlin.webp"
          x="862"
          y="234"
          width="392"
          height="392"
        />
        <image
          href="/images/network/home.webp"
          x="454"
          y="600"
          width="372"
          height="372"
        />
        <image
          href="/images/network/firewall.webp"
          x="542"
          y="402"
          width="196"
          height="126"
        />
      </g>
      <g
        fill="none"
        strokeWidth="11"
        strokeLinecap="round"
        strokeLinejoin="round"
      >
        <path className="allowed" stroke="#adff51" d="M618 462 l15 15 29 -31" />
        <path
          className="refused"
          stroke="#ff6752"
          d="M624 446 l32 32 M656 446 l-32 32"
        />
      </g>

      {routes.map(({ name, size }) => (
        <g className={`parcel ${name}`} key={name}>
          <svg
            x={-size / 2}
            y={-size / 2}
            width={size}
            height={size}
            viewBox={name === "stranger" ? "0 112 112 112" : "0 0 112 112"}
            overflow="hidden"
          >
            <use href="#pieces" />
          </svg>
        </g>
      ))}
    </svg>
  );
}
