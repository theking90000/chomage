"use client";

import { Kicker } from "@/components/Kicker";
import { useSequence } from "@/hooks/useDemo";
import "./vpn.css";

const phases = [
  { state: "waiting", label: "On demand" },
  { state: "linking", label: "Linking…" },
  { state: "connected", label: "Connected" },
];
const connectionTimes = [300, 1500];

const locations = [
  {
    site: "relay",
    model: "rental",
    title: "Rented server",
    detail: "Public IP · VPN only",
  },
  {
    site: "homebase",
    model: "home",
    title: "At home",
    detail: "No public IP needed",
  },
  {
    site: "cafe",
    model: "laptop",
    title: "At the café",
    detail: "Your laptop",
  },
];

export function Vpn() {
  const { ref, step } = useSequence<HTMLDivElement>(connectionTimes);
  const { state, label } = phases[step];
  return (
    <section className="block wrap split" id="vpn" aria-labelledby="vpn-title">
      <div className="side">
        <Kicker number="02">Private VPN</Kicker>
        <h2 id="vpn-title">Reach your servers from anywhere.</h2>
        <p>
          Connect from your laptop through a rented server. No ports to open at
          home.
        </p>
      </div>
      <div ref={ref} className={`vpnboard board ${state}`} id="map">
        <div className="mapinner">
          <svg
            className="route"
            viewBox="0 0 640 440"
            preserveAspectRatio="none"
            aria-hidden="true"
          >
            <path d="M108 288Q100 88 300 88" />
            <path d="M532 288Q540 88 340 88" className="lastpath" />
          </svg>
          {locations.map(({ site, model, title, detail }) => (
            <div className={`site ${site}`} key={site}>
              <i className={`model ${model}`} aria-hidden="true" />
              <b>{title}</b>
              <span>{detail}</span>
            </div>
          ))}
          <div className="tunnel">
            <i className="dot" />
            <span>{label}</span>
          </div>
        </div>
      </div>
    </section>
  );
}
