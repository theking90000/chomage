"use client";

import Image from "next/image";
import { Kicker } from "@/components/Kicker";
import { useDemo } from "@/hooks/useDemo";
import "./agent.css";

export function Agent() {
  const { ref, active } = useDemo<HTMLDivElement>();
  return (
    <section
      className="block wrap"
      id="operators"
      aria-labelledby="operators-title"
    >
      <div className="head spread">
        <div>
          <Kicker number="04">Kubernetes operators</Kicker>
          <h2 id="operators-title">Your setup stays in sync.</h2>
        </div>
        <p>
          An agent checks your server against your plan, fixes any differences
          and checks again.
        </p>
      </div>
      <div
        ref={ref}
        className="scene board"
        data-active={active}
        role="img"
        aria-label="An agent spots a missing orange key on the server and restores it to match your plan. The arrows keep turning as the agent continues to check."
      >
        <div className="plan">
          <Image
            alt=""
            src="/images/agent/plan.webp"
            width={660}
            height={660}
          />
          <span>Your plan</span>
        </div>
        <div className="technician">
          <Image
            className="check-loop"
            alt=""
            src="/images/agent/loop.webp"
            width={960}
            height={960}
          />
          <Image
            alt=""
            src="/images/agent/technician.webp"
            width={500}
            height={500}
          />
        </div>
        <div className="server">
          <Image
            alt=""
            src="/images/agent/server.webp"
            width={720}
            height={720}
          />
          <Image
            className="keycap"
            alt=""
            src="/images/agent/key.webp"
            width={280}
            height={280}
          />
          <span>Your server</span>
        </div>
      </div>
    </section>
  );
}
