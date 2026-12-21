"use client";

import { Fragment } from "react";
import { Icon } from "@/components/Icon";
import { Kicker } from "@/components/Kicker";
import { useSequence } from "@/hooks/useDemo";
import "./healing.css";

const phases = [
  { at: 0, label: "In sync", ready: 3 },
  { at: 600, label: "Copy lost", ready: 2, action: "Detect" },
  { at: 1550, label: "One short", ready: 2, action: "Compare" },
  { at: 2650, label: "Starting…", ready: 2, action: "Replace" },
  { at: 4100, label: "Checking…", ready: 2, action: "Check" },
  { at: 5700, label: "In sync", ready: 3 },
];
const transitionsMs = phases.slice(1).map(({ at }) => at);
const actions = phases.flatMap(({ action }) => (action ? [action] : []));
const target = phases[0].ready;

function ReplicaChart({
  started,
  complete,
}: {
  started: boolean;
  complete: boolean;
}) {
  return (
    <div className="plot">
      <div className="spread">
        <div className="row legend">
          <span>Running</span>
          <span>Target</span>
        </div>
        <span className="micro">Time →</span>
      </div>
      <svg
        viewBox="0 0 400 75"
        preserveAspectRatio="none"
        role="img"
        aria-label="The number of running copies drops from three to two and returns to the target of three."
      >
        <path
          d="M0 17H400"
          stroke="#18182085"
          strokeWidth="2"
          strokeDasharray="4 5"
        />
        <path d="M0 59H400" stroke="#18182055" strokeDasharray="4 5" />
        <path
          className={started && !complete ? "trace" : undefined}
          d={started ? "M0 17H65V59H335V17H400" : "M0 17H400"}
          pathLength="1"
          fill="none"
          stroke="var(--blue)"
          strokeWidth="3"
          strokeLinecap="round"
          strokeLinejoin="round"
          vectorEffect="non-scaling-stroke"
        />
      </svg>
    </div>
  );
}

export function SelfHealing() {
  const { ref, step } = useSequence<HTMLDivElement>(transitionsMs);
  const phase = phases[step];

  return (
    <section className="block split wrap" id="how" aria-labelledby="how-title">
      <div className="side">
        <Kicker number="05">Self-healing</Kicker>
        <h2 id="how-title">What if it crashes?</h2>
        <p>
          You want three copies of your site running. If one fails, Kubernetes
          starts a replacement.
        </p>
      </div>
      <div ref={ref} className="board" id="loop" data-action={phase.action}>
        <div className="spread">
          <b id="count">
            <span>Copies running</span> {phase.ready} / {target}
          </b>
          <span
            role="status"
            className={phase.ready === target ? "pill" : "pill alert"}
          >
            <i className="dot" aria-hidden="true" />
            {phase.label}
          </span>
        </div>
        <div className="center pods" aria-hidden="true">
          {Array.from({ length: target }, (_, index) => (
            <div key={index} className="pod" />
          ))}
        </div>
        <div className="steps">
          {actions.map((action, index) => (
            <Fragment key={action}>
              <b className={action === phase.action ? "on" : undefined}>
                {action}
              </b>
              <Icon name={index === actions.length - 1 ? "i-loop" : "arr"} />
            </Fragment>
          ))}
        </div>
        <ReplicaChart
          started={step > 0}
          complete={step === transitionsMs.length}
        />
      </div>
    </section>
  );
}
