"use client";
import Image from "next/image";
import { Kicker } from "@/components/Kicker";
import { useSequence } from "@/hooks/useDemo";
import "./healing.css";

const times = [1400, 3000, 4900, 6300];
const stages = ["Running", "Offline", "Replacing", "Checking", "Running"];
export function SelfHealing() {
  const { ref, step } = useSequence<HTMLDivElement>(times);
  return (
    <section id="how" aria-labelledby="healing-title">
      <div className="wrap">
        <div className="head spread">
          <div>
            <Kicker number="06">Self-healing</Kicker>
            <h2 id="healing-title">Still open for business.</h2>
          </div>
          <p>
            One copy of your shop crashes. The other two keep serving visitors
            while Kubernetes replaces it.
          </p>
        </div>
        <div ref={ref} className="storefront" data-step={step}>
          <div className="shopWindow">
            <Image
              src="/images/story/storefront.webp"
              alt="An online shop on a computer with a striped awning"
              width={1254}
              height={1254}
              unoptimized
            />
            <strong>Shop online</strong>
          </div>
          <svg
            className="feeds"
            aria-hidden="true"
            viewBox="0 0 300 300"
            preserveAspectRatio="none"
          >
            {[44, 150, 256].map((y) => (
              <g key={y}>
                <path d={"M0 150 C150 150 148 " + y + " 300 " + y} />
                <path
                  className="delivery"
                  pathLength="100"
                  d={"M0 150 C150 150 148 " + y + " 300 " + y}
                />
              </g>
            ))}
          </svg>
          <div className="shopCopies">
            {[1, 2, 3].map((n) => (
              <div key={n}>
                <i aria-hidden="true" />
                <span>Copy 0{n}</span>
                <b>{n === 2 ? stages[step] : "Running"}</b>
              </div>
            ))}
          </div>
        </div>
      </div>
    </section>
  );
}
