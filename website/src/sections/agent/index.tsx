"use client";

import Image from "next/image";
import { Icon } from "@/components/Icon";
import { Kicker } from "@/components/Kicker";
import { useDemo } from "@/hooks/useDemo";
import "./agent.css";

function CheckLoop() {
  return (
    <svg className="check-loop" viewBox="0 0 320 320" aria-hidden="true">
      <defs>
        <radialGradient
          id="loop-blue"
          gradientUnits="userSpaceOnUse"
          cx="160"
          cy="160"
          r="135"
        >
          <stop offset=".87" stopColor="#3831c0" />
          <stop offset=".92" stopColor="#5144fe" />
          <stop offset=".97" stopColor="#809aff" />
          <stop offset="1" stopColor="#4651ee" />
        </radialGradient>
        <linearGradient id="loop-tip" x2="1" y2="1">
          <stop stopColor="#91b4ff" />
          <stop offset=".6" stopColor="#5a60ff" />
          <stop offset="1" stopColor="#3a2aca" />
        </linearGradient>
        <g id="loop-arrow" strokeLinecap="round" strokeLinejoin="round">
          <path
            d="M37 134A126 126 0 0 1 270 99"
            fill="none"
            stroke="url(#loop-blue)"
            strokeWidth="17"
          />
          <path
            d="M251 101L280 122L286 84Z"
            fill="url(#loop-tip)"
            stroke="url(#loop-tip)"
            strokeWidth="9"
          />
        </g>
      </defs>
      <use href="#loop-arrow" />
      <use href="#loop-arrow" transform="rotate(180 160 160)" />
    </svg>
  );
}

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
          <CheckLoop />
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
          <i className="verified">
            <Icon name="check" />
          </i>
          <span>Your server</span>
        </div>
      </div>
    </section>
  );
}
