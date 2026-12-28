import Image from "next/image";
import type { ReactNode } from "react";
import { Header } from "../overview/Header";
import { Footer } from "../overview/Footer";
import { Kicker } from "@/components/Kicker";
import { Icon } from "@/components/Icon";
import { Scene } from "./Scene";
import "../overview/overview.css";
import "./story.css";

export function Story({ children }: { children: ReactNode }) {
  return (
    <>
      <Header />
      <main id="main">{children}</main>
      <Footer />
    </>
  );
}
export function Art({
  name,
  eager = false,
}: {
  name: string;
  eager?: boolean;
}) {
  return (
    <Image
      alt=""
      width={eager ? 1254 : 627}
      height={eager ? 1254 : 627}
      className={"toy toy-" + name}
      unoptimized
      loading={eager ? "eager" : "lazy"}
      src={"/images/story/" + name + ".webp"}
    />
  );
}

export function Intro({
  label,
  title,
  accent,
  text,
  art,
  points,
}: {
  label: string;
  title: string;
  accent: string;
  text: string;
  art: string;
  points: [string, string];
}) {
  return (
    <section className={"storyIntro wrap " + art}>
      <div className="storyTitle">
        <div className="kicker">
          <Icon name="star" className="spin" />
          {label}
        </div>
        <h1>
          {title} <em>{accent}</em>
        </h1>
        <p>{text}</p>
        <a href="#first" className="btn">
          Take a closer look <Icon name="down" />
        </a>
      </div>
      <Scene className="cast">
        <Art name={art} eager />
        <span className="pin">{points[0]}</span>
        <span className="pin">{points[1]}</span>
      </Scene>
    </section>
  );
}

type Chapter = {
  id?: string;
  number: string;
  label: string;
  title: string;
  text?: string;
};
export function Feature({
  id,
  number,
  label,
  title,
  text,
  children,
  reverse = false,
  tone = "",
  scene = "",
}: {
  children: ReactNode;
  reverse?: boolean;
  tone?: string;
  scene?: string;
} & Chapter) {
  return (
    <section id={id} className={"chapter " + tone}>
      <div className={"wrap storyFeature" + (reverse ? " reverse" : "")}>
        <div className="side">
          <Kicker number={number}>{label}</Kicker>
          <h2>{title}</h2>
          <p>{text}</p>
        </div>
        <Scene className={"showcase " + scene}>{children}</Scene>
      </div>
    </section>
  );
}
export function Gallery({
  id,
  number,
  title,
  label,
  items,
  variant = "",
}: Chapter & { items: [string, string, string][]; variant?: string }) {
  return (
    <section id={id} className={"collection " + variant}>
      <div className="wrap">
        <div className="head">
          <Kicker number={number}>{label}</Kicker>
          <h2>{title}</h2>
        </div>
        <Scene className="shelf">
          {items.map(([name, heading, line]) => (
            <article key={name}>
              <Art name={name} />
              <div>
                <h3>{heading}</h3>
                <p>{line}</p>
              </div>
            </article>
          ))}
        </Scene>
      </div>
    </section>
  );
}
export function Exit({
  title,
  href,
  link,
  art,
}: {
  title: string;
  href: string;
  link: string;
  art: string;
}) {
  return (
    <section className="storyExit">
      <div className="wrap">
        <div>
          <h2>{title}</h2>
          <a href={href} className="btn">
            {link}
            <span aria-hidden="true">↗</span>
          </a>
        </div>
        <Art name={art} />
      </div>
    </section>
  );
}
