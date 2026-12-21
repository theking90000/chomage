"use client";

import Image from "next/image";
import { Icon } from "@/components/Icon";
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
          An agent reads your settings, checks your server and fixes what’s out
          of place.
        </p>
      </div>
      <div
        ref={ref}
        className="scene board"
        data-active={active}
        role="img"
        aria-label="An agent scans your plan, spots a missing orange key on the server, fits it into place and checks that the server now matches your plan."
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
          <i className="verified">
            <Icon name="check" />
          </i>
          <span>Your server</span>
        </div>
        <div className="technician">
          <Image
            alt=""
            src="/images/agent/technician.webp"
            width={500}
            height={500}
          />
          <i className="beam read" />
          <i className="beam inspect" />
        </div>
      </div>
    </section>
  );
}
