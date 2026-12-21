"use client";

import { Kicker } from "@/components/Kicker";
import { useDemo } from "@/hooks/useDemo";
import "./crew.css";

const agents = [
  "I keep your apps in sync with Git.",
  "I find updates that match your rules.",
  "I check what each app can change.",
];

export function Crew() {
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
          <h2 id="operators-title">Meet your cluster crew.</h2>
        </div>
        <p>
          These agents keep working on your servers even when you close your
          laptop.
        </p>
      </div>
      <div className="crew board" ref={ref} data-active={active}>
        {agents.map((line) => (
          <div className="agent" key={line}>
            <p>{line}</p>
            <i aria-hidden="true" />
          </div>
        ))}
      </div>
    </section>
  );
}
