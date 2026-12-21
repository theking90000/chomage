"use client";

import { useEffect, useState, type CSSProperties } from "react";
import { Icon } from "@/components/Icon";
import { Kicker } from "@/components/Kicker";
import { useDemo } from "@/hooks/useDemo";
import { repository } from "@/lib/links";
import "./operators.css";

const durationMs = 3000;

const stages = [
  {
    owner: "Developer",
    action: "Ships a change",
    detail: "A developer shares new Chomage code on GitHub.",
    icon: "obj0",
  },
  {
    owner: "Builder",
    action: "Packs the release",
    detail: "The build service tests the update and publishes a package.",
    icon: "obj1",
  },
  {
    owner: "Updater",
    action: "Spots the update",
    detail: "The updater checks your rules before asking for the new version.",
    icon: "obj2",
  },
  {
    owner: "Editor",
    action: "Saves your choice",
    detail:
      "After checking permission, the editor saves the exact version in your private Git repository.",
    icon: "obj3",
  },
  {
    owner: "Flux",
    action: "Reads the change",
    detail: "Flux brings the new instructions from Git to your servers.",
    icon: "obj4",
  },
  {
    owner: "Operator",
    action: "Picks the package",
    detail: "The current operator points your system to that exact package.",
    icon: "obj5",
  },
  {
    owner: "Flux",
    action: "Installs the update",
    detail: "Flux installs the new version, including the operator itself.",
    icon: "obj4",
  },
  {
    owner: "New operator",
    action: "Takes over",
    detail:
      "The new operator checks your apps and picks up where the old one left off.",
    icon: "obj5",
  },
];

function UpdateSteps({ active, paused }: { active: boolean; paused: boolean }) {
  const [selected, setSelected] = useState(0);
  const [manual, setManual] = useState(false);
  // Reset on exit without remounting controls and losing keyboard focus on entry.
  const visible = active || paused;
  const [wasVisible, setWasVisible] = useState(visible);
  if (visible !== wasVisible) {
    setWasVisible(visible);
    if (!visible) {
      setSelected(0);
      setManual(false);
    }
  }

  const playing = active && !manual && selected < stages.length - 1;
  const current = stages[selected];

  useEffect(() => {
    if (!playing) return;
    const timeout = window.setTimeout(
      () => setSelected(selected + 1),
      durationMs,
    );
    return () => window.clearTimeout(timeout);
  }, [selected, playing]);

  return (
    <>
      <div className="spread">
        <span className="micro">
          Step {selected + 1} of {stages.length}
        </span>
        <a
          className="more"
          href={`${repository}/blob/main/docs/resources/update-policy.md#platform-authority`}
        >
          How to enable it <Icon name="out" />
        </a>
      </div>
      <div
        className={playing ? "rail playing" : "rail"}
        role="group"
        aria-label="Automatic update steps"
        style={{ "--duration": `${durationMs}ms` } as CSSProperties}
      >
        {stages.map(({ owner, action, icon }, index) => {
          const done = index < selected;
          const isCurrent = index === selected;
          return (
            <button
              type="button"
              className={`stage${isCurrent ? " selected" : done ? " done" : ""}`}
              key={action}
              aria-pressed={isCurrent}
              aria-controls="handoff"
              onClick={() => {
                setManual(true);
                setSelected(index);
              }}
            >
              <i className={`icon ${icon}`} aria-hidden="true" />
              <span className="badge" aria-hidden="true">
                {done ? (
                  <Icon name="check" />
                ) : (
                  String(index + 1).padStart(2, "0")
                )}
              </span>
              <span className="actor">{owner}</span>
              <small>{action}</small>
              {index < stages.length - 1 && (
                <i className="way" aria-hidden="true" />
              )}
            </button>
          );
        })}
      </div>
      <div
        className="flowstatus"
        id="handoff"
        aria-live={manual ? "polite" : "off"}
        aria-atomic="true"
      >
        <span className="micro">
          {String(selected + 1).padStart(2, "0")} / {current.owner}
        </span>
        <span>{current.detail}</span>
      </div>
    </>
  );
}

export function Operators() {
  const { ref, active, paused } = useDemo<HTMLDivElement>();
  return (
    <section
      className="block wrap"
      id="operators"
      aria-labelledby="operators-title"
    >
      <div className="head spread">
        <div>
          <Kicker number="06">Automatic updates</Kicker>
          <h2 id="operators-title">Even Chomage can update itself.</h2>
        </div>
        <p>Turn on automatic updates and let each helper do its part.</p>
      </div>
      <div className="flowboard board" ref={ref}>
        <UpdateSteps active={active} paused={paused} />
      </div>
    </section>
  );
}
