"use client";
import Image from "next/image";
import { Kicker } from "@/components/Kicker";
import { useSequence } from "@/hooks/useDemo";
import "./loop.css";

const phases = ["Observe", "Compare", "Act", "Check"];
const states = [
  "Site offline",
  "Should be live",
  "Starting site",
  "Testing page",
  "Site responds",
  "Matches plan",
  "✓ In sync",
];
const times = [1400, 2800, 4200, 5600, 7000, 8400];

export function ReconciliationLoop() {
  const { ref, step } = useSequence<HTMLDivElement>(times);
  const done = step === times.length;
  return (
    <section className="reconcileLoop" aria-labelledby="loop-title">
      <div className="wrap">
        <div className="side">
          <Kicker number="03">Reconciliation loop</Kicker>
          <h2 id="loop-title">
            And then,
            <br />
            check again.
          </h2>
          <p>
            A website can start and still fail to load. Chomage checks the page
            again. Once it responds, there’s nothing left to change.
          </p>
        </div>
        <div
          ref={ref}
          className="cycle"
          data-done={done}
          role="img"
          aria-label="Observe the site, compare it with your plan, start it if needed and check again. Stop when the site is online."
        >
          <svg
            viewBox="0 0 400 400"
            fill="none"
            stroke="currentColor"
            strokeWidth="3"
            aria-hidden="true"
          >
            <circle cx="200" cy="200" r="140" />
            {phases.map((phase, i) => (
              <path
                key={phase}
                transform={`rotate(${45 + i * 90} 200 200)`}
                d="M190 50 L201 60 190 70"
                strokeLinecap="round"
                strokeLinejoin="round"
              />
            ))}
          </svg>
          <div
            className="cyclePointer"
            style={{ transform: `rotate(${Math.min(step, 5) * 90}deg)` }}
          />
          {phases.map((phase, i) => (
            <span key={phase} data-current={!done && step % 4 === i}>
              {phase}
            </span>
          ))}
          <div className="cycleSite">
            <Image
              src="/images/story/web.webp"
              alt=""
              width={627}
              height={627}
              unoptimized
            />
            <strong>{states[step]}</strong>
          </div>
        </div>
      </div>
    </section>
  );
}
