"use client";
import Image from "next/image";
import { Kicker } from "@/components/Kicker";
import { useDemo } from "@/hooks/useDemo";
import { Traffic } from "./Traffic";
import "./network.css";

const sites = [
  { name: "Paris", id: "paris", width: 590, height: 712 },
  { name: "Home", id: "home", width: 582, height: 600 },
  { name: "Berlin", id: "berlin", width: 598, height: 720 },
];

export function Network() {
  const { ref, active } = useDemo<HTMLDivElement>();
  return (
    <section className="wrap" id="mesh" aria-labelledby="network-title">
      <Kicker number="03">Across cities</Kicker>
      <h2 id="network-title">
        Miles apart. <span>One network.</span>
      </h2>
      <p>
        Your home computer and rented servers talk over private, encrypted
        connections.
      </p>
      <div ref={ref} className="cityscape" data-active={active}>
        <Traffic />
        {sites.map(({ name, id, width, height }) => (
          <figure className={"island island-" + id} key={id}>
            <Image
              src={"/images/network/" + id + "-server.webp"}
              alt=""
              width={width}
              height={height}
              unoptimized
            />
            <figcaption>{name}</figcaption>
          </figure>
        ))}
      </div>
    </section>
  );
}
