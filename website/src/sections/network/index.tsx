"use client";

import Image from "next/image";
import { Kicker } from "@/components/Kicker";
import { useDemo } from "@/hooks/useDemo";
import { Traffic } from "./Traffic";
import "./network.css";

export function Network() {
  const { ref, active } = useDemo<HTMLElement>();
  return (
    <section className="block wrap" id="mesh" aria-labelledby="network-title">
      <div className="side">
        <Kicker number="03">Custom networks</Kicker>
        <h2 id="network-title">Adapts to your setup.</h2>
        <p>One encrypted network, wherever you host.</p>
      </div>
      <figure
        id="fabric"
        ref={ref}
        data-active={active}
        role="img"
        aria-label="A home PC and Raspberry Pi connect out over the internet to rented servers in Paris and Berlin. The home firewall lets replies return over those encrypted connections and blocks new, unsolicited incoming connections."
      >
        <Image
          className="maquette"
          alt=""
          width={1280}
          height={1024}
          src="/images/network/diorama.webp"
        />
        <Traffic />
      </figure>
    </section>
  );
}
