"use client";
import Image from "next/image";
import { Kicker } from "@/components/Kicker";
import { useSequence } from "@/hooks/useDemo";
import "./vpn.css";

const times = [1100, 2300];
export function Vpn() {
  const { ref, step } = useSequence<HTMLDivElement>(times);
  return (
    <section id="vpn" aria-labelledby="vpn-title">
      <div className="wrap tunnelLayout">
        <div className="side">
          <Kicker number="02">Private network</Kicker>
          <h2 id="vpn-title">
            Away from home.
            <br />
            <em>Still connected.</em>
          </h2>
          <p>
            Open the photo album on your home server from your laptop. Your
            photos stay private, even on public Wi-Fi.
          </p>
          <div ref={ref} className="journey" data-step={step}>
            <span>Laptop</span>
            <i />
            <svg
              viewBox="0 0 24 24"
              aria-label="Encrypted connection"
              role="img"
            >
              <rect x="4" y="10" width="16" height="12" rx="3" />
              <path d="M7 10V7a5 5 0 0 1 10 0v3M12 15v2" />
            </svg>
            <i />
            <span>Home server</span>
          </div>
        </div>
        <div className="tunnelArt">
          <Image
            src="/images/story/tunnel.webp"
            alt="A padlock secures the cable linking a laptop to a home server."
            width={1536}
            height={1024}
            unoptimized
          />
        </div>
      </div>
    </section>
  );
}
