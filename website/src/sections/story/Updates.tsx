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
        <Kicker number="07">Updates</Kicker>
        <h2 id="release-title">
          Two apps. <em>Two rules.</em>
        </h2>
        <div className="editions" ref={ref} data-step={step}>
          <article>
            <Image
              width={887}
              height={887}
              src="/images/story/site-release.webp"
              alt=""
              unoptimized
            />
            <div>
              <h3>Website</h3>
              <p>Install automatically</p>
              <span>
                {
                  [
                    "Version 1.0",
                    "Update found",
                    "Installing…",
                    "Version 1.1 installed",
                  ][step]
                }
              </span>
            </div>
          </article>
          <article>
            <Image
              width={886}
              height={887}
              src="/images/story/album-release.webp"
              alt=""
              unoptimized
            />
            <div>
              <h3>Photos</h3>
              <p>Wait for my approval</p>
              <span>{step === 0 ? "Version 1.0" : "1.1 available"}</span>
            </div>
          </article>
        </div>
      </div>
    </section>
  );
}
