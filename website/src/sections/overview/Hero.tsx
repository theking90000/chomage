import Link from "next/link";
import Image from "next/image";
import { Icon } from "@/components/Icon";
import { Technologies } from "./Technologies";

const layers = [
  {
    href: "#apps",
    label: "Clusters",
    x: 347,
    y: 123,
    lead: "400 70H480",
    position: { top: "14%", right: "-2%" },
  },
  {
    href: "#vpn",
    label: "Private network",
    x: 194,
    y: 274,
    lead: "150 230H70",
    position: { top: "46%", left: "-3%" },
  },
  {
    href: "#cluster",
    label: "Servers",
    x: 389,
    y: 416,
    lead: "420 385H475",
    position: { top: "77%", right: "-1%" },
  },
];

function StackIllustration() {
  return (
    <div className="device">
      <picture>
        <source
          media="(max-width: 740px)"
          srcSet="/images/hero/stack-mobile.webp"
        />
        <Image
          src="/images/hero/stack.webp"
          alt="Three layers of a personal cluster, with apps on top, a WireGuard router and a Talos server"
          width={1254}
          height={1254}
          unoptimized
          loading="eager"
          fetchPriority="high"
        />
      </picture>
      <svg viewBox="0 0 550 500" className="leads" aria-hidden="true">
        {layers.map(({ href, x, y, lead }) => (
          <g key={href}>
            <path d={`M${x} ${y} ${lead}`} />
            <circle cx={x} cy={y} r={6.5} />
          </g>
        ))}
      </svg>
      {layers.map(({ href, label, position }) => (
        <a key={href} className="tag" style={position} href={href}>
          {label} <Icon name="out" />
        </a>
      ))}
    </div>
  );
}

export function Hero() {
  return (
    <>
      <section className="hero wrap" aria-label="Overview">
        <div className="intro">
          <div className="kicker">
            <Icon name="star" className="spin" />
            Open-source infrastructure
          </div>
          <h1>
            Your stack, <span>in sync.</span>
          </h1>
          <p>
            Describe your infrastructure. Chomage agents keep your machines,
            networks and clusters in sync.
          </p>
          <div className="actions row">
            <a className="btn" href="#cluster">
              See how it works <Icon name="down" />
            </a>
            <Link prefetch={false} className="btn light" href="/docs">
              Read the docs <Icon name="out" />
            </Link>
          </div>
        </div>
        <StackIllustration />
      </section>
      <Technologies />
    </>
  );
}
