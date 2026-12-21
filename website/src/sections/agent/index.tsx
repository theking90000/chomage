"use client";

import Image from "next/image";
import { Icon } from "@/components/Icon";
import { Kicker } from "@/components/Kicker";
import { useSequence } from "@/hooks/useDemo";
import "./agent.css";

const scenes = [
  { at: 0, line: "Your website is running." },
  { at: 1100, line: "You added Photos to your list." },
  { at: 3000, line: "I can’t find Photos on the server.", photos: "Missing" },
  { at: 5000, line: "I’ll install Photos.", photos: "Installing" },
  {
    at: 7200,
    line: "Photos was missing. Now it’s running.",
    photos: "Running",
  },
];
const timings = scenes.slice(1).map(({ at }) => at);

export function Agent() {
  const { ref, step } = useSequence<HTMLDivElement>(timings);
  const { line, photos } = scenes[step];

  return (
    <section
      className="block wrap"
      id="operators"
      aria-labelledby="operators-title"
    >
      <div className="head spread">
        <div>
          <Kicker number="04">Kubernetes operators</Kicker>
          <h2 id="operators-title">You choose what runs.</h2>
        </div>
        <p>
          An agent checks what’s running against your list in Git. It installs
          missing apps, then checks again.
        </p>
      </div>
      <div
        ref={ref}
        className="scene board"
        data-state={photos}
        role="img"
        aria-label="You add Photos to your list in Git. The agent finds only your website running on the server, installs Photos, then checks that both apps are running."
      >
        <div className="source">
          <i className="icon obj0" />
          <h3>Your list in Git</h3>
          <div className="apps">
            <div>
              Website <Icon name="check" />
            </div>
            <div className="photos" hidden={step === 0}>
              Photos <Icon name="check" />
            </div>
          </div>
        </div>
        <div className="agent">
          <p>{line}</p>
          <Image
            alt=""
            src="/images/models/agent.webp"
            width={540}
            height={540}
          />
        </div>
        <div className="server">
          <i className="icon obj6" />
          <h3>On your server</h3>
          <div className="apps">
            <div>
              Website <span>Running</span>
            </div>
            <div className="photos" hidden={!photos}>
              Photos <span>{photos}</span>
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}
