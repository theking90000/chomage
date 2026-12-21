// Both the paths and the animation coordinates use the original 1280 × 1024 artwork.
// Each row in packets.webp holds 21 views of the same model at 112 px per frame.
const routes = [
  { name: "homeLink", size: 73 },
  { name: "leftLink", size: 92 },
  { name: "rightLink", size: 92 },
  { name: "stranger", size: 72 },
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
        <linearGradient id="glass" x2=".28" y2="1">
          <stop stopColor="#155b58" />
          <stop offset=".18" stopColor="#66ffbc" />
          <stop offset=".24" stopColor="#26dd90" />
          <stop offset=".69" stopColor="#00895c" />
          <stop offset="1" stopColor="#00604a" />
        </linearGradient>
        <linearGradient id="ruby" x2=".32" y2="1">
          <stop stopColor="#88100b" />
          <stop offset=".17" stopColor="#ff9883" />
          <stop offset=".31" stopColor="#ff4434" />
          <stop offset=".79" stopColor="#bd100b" />
          <stop offset="1" stopColor="#7c0810" />
        </linearGradient>
        <path
          id="enamel"
          d="M650 324Q661 331 677 334Q674 361 650 375Q625 360 624 334Q639 332 650 324Z"
        />
        <path
          id="tickFace"
          transform="translate(650 350) scale(0.76) translate(-616 -471)"
          d="M597 470L610 483L635 458"
        />
        <path
          id="crossFace"
          transform="translate(650 350) scale(0.76) translate(-616 -471)"
          d="M602 457L630 485M602 485L630 457"
        />
      </defs>
      <g className="allowed">
        <use
          href="#enamel"
          fill="url(#glass)"
          stroke="#055e47"
          strokeWidth="2"
        />
        <use href="#tickFace" className="cut" stroke="#00492e" y="3" />
        <use href="#tickFace" className="cut" stroke="white" />
      </g>
      <g className="refused">
        <use
          href="#enamel"
          fill="url(#ruby)"
          stroke="#851201"
          strokeWidth="2"
        />
        <use href="#crossFace" className="cut" stroke="#7d0f09" y="3" />
        <use href="#crossFace" className="cut" stroke="white" />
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
