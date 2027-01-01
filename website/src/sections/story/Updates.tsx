"use client";
import Image from "next/image";
import { Kicker } from "@/components/Kicker";
import { useSequence } from "@/hooks/useDemo";
import "./updates.css";

const times = [1300, 2900, 4600];
export function Updates() {
  const { ref, step } = useSequence<HTMLDivElement>(times);
  return (
    <section id="updates" aria-labelledby="release-title">
      <div className="wrap">
        <Kicker number="07">Reconciliation</Kicker>
        <h2 id="release-title">
          One system. <em>Two roles.</em>
        </h2>
        <div className="editions" ref={ref} data-step={step}>
          <article>
            <Image
              width={887}
              height={887}
              src="/images/story/notebook.webp"
              alt=""
              unoptimized
            />
            <div>
              <h3>chomage-k8s</h3>
              <p>Manage your infrastructure</p>
              <span>
                {
                  [
                    "Reading resources",
                    "Checking machines",
                    "Applying settings…",
                    "Settings verified",
                  ][step]
                }
              </span>
            </div>
          </article>
          <article>
            <Image
              width={886}
              height={887}
              src="/images/story/cluster.webp"
              alt=""
              unoptimized
            />
            <div>
              <h3>chomage-operator</h3>
              <p>Maintain the operator and Flux</p>
              <span>
                {step === 0 ? "Reading resources" : "Checking the cluster"}
              </span>
            </div>
          </article>
        </div>
      </div>
    </section>
  );
}
