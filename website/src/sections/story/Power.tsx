"use client";
import Image from "next/image";
import { Kicker } from "@/components/Kicker";
import { useSequence } from "@/hooks/useDemo";
import { ScrollScene } from "./Scene";
import "./power.css";

const times = [1600, 4100, 5400, 6900, 8300];
const events = [
  "Installing update",
  "Power lost",
  "Power restored",
  "Checking installed version",
  "Checking website",
  "Website back online",
];
export function Power() {
  const { ref, step } = useSequence<HTMLDivElement>(times);
  return (
    <ScrollScene kind="outage">
      <div className="blackout" data-stage={step} ref={ref}>
        <div className="wrap">
          <div className="side">
            <Kicker number="04">Interruption</Kicker>
            <h2>
              Lights out.
              <br />
              Now what?
            </h2>
            <p>
              The power cuts out halfway through an update. When it returns,
              Chomage checks what’s installed before deciding what to do next.
            </p>
            <div className="powerEvent">
              <i />
              {events[step]}
            </div>
          </div>
          <div className="powerUnit">
            <Image
              src="/images/story/powerbox.webp"
              width={1254}
              height={1254}
              alt="A home server with a green power light that goes out during the outage"
              unoptimized
            />
            <Image
              src="/images/story/unpowered.webp"
              width={1254}
              height={1254}
              alt=""
              unoptimized
            />
          </div>
        </div>
      </div>
    </ScrollScene>
  );
}
