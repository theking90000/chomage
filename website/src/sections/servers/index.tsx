"use client";
import Link from "next/link";
import Image from "next/image";
import { Fragment, useRef, useState } from "react";
import { Icon } from "@/components/Icon";
import { Kicker } from "@/components/Kicker";
import { useSequence } from "@/hooks/useDemo";
import "./servers.css";

const machines = [
  { model: "desktop", label: "Spare", type: "PC" },
  { model: "house", label: "Home", type: "server" },
  { model: "rack", label: "Rented", type: "server" },
];
const joinTimes = [350, 1200];

function Fleet() {
  const { ref, step } = useSequence<HTMLDivElement>(joinTimes);
  return (
    <div ref={ref} className="fleet board" data-count={step + 1}>
      <div className="machines">
        {machines.map(({ model, label, type }, index) => (
          <Fragment key={model}>
            {index > 0 && (
              <div
                aria-hidden="true"
                className={index === 2 ? "cable second" : "cable"}
              >
                <i />
              </div>
            )}
            <div className="machine">
              <Image
                className={"unit unit-" + model}
                width={600}
                height={600}
                src={
                  model === "desktop"
                    ? "/images/models/desktop.webp"
                    : "/images/story/" + model + ".webp"
                }
                alt=""
                unoptimized
              />
              <h3>
                {label} <span>{type}</span>
              </h3>
            </div>
          </Fragment>
        ))}
      </div>
    </div>
  );
}

function Requirements() {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  return (
    <div
      onKeyDown={(event) => {
        if (open && event.key === "Escape") {
          setOpen(false);
          trigger.current?.focus();
        }
      }}
    >
      <div className="spread hint">
        <span>One setup, wherever they live.</span>
        <button
          type="button"
          ref={trigger}
          id="aboutServers"
          aria-expanded={open}
          aria-controls="requirements"
          onClick={() => setOpen(!open)}
        >
          What can I connect?
          <svg className="i" viewBox="0 0 24 24" aria-hidden="true">
            <path d="M4 12h16M12 4v16" />
          </svg>
        </button>
      </div>
      <div id="requirements" inert={!open}>
        <div>
          <div className="requirementsInner">
            <p>
              Chomage can install Talos Linux on a Debian 13 virtual machine
              running on KVM. <strong>Back up your files first.</strong>{" "}
              Installing Talos erases the system disk.
            </p>
            <Link
              prefetch={false}
              className="more"
              href="/docs/guides/machines"
            >
              Setup guide <Icon name="out" />
            </Link>
          </div>
        </div>
      </div>
    </div>
  );
}

export function Servers() {
  return (
    <section
      className="block wrap"
      id="cluster"
      aria-labelledby="servers-title"
    >
      <div className="head">
        <Kicker number="01">Servers</Kicker>
        <h2 id="servers-title">Start with what you have.</h2>
      </div>
      <Fleet />
      <Requirements />
    </section>
  );
}
