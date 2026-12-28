"use client";

import { Icon } from "@/components/Icon";
import { useMotion } from "@/components/Motion";
import { repository } from "@/lib/links";
import { Brand } from "./Brand";

export function Footer() {
  const { paused, toggle } = useMotion();

  return (
    <footer className="site-footer wrap spread">
      <Brand href="/" />
      <div className="row">
        <button id="motion" className="more" type="button" onClick={toggle}>
          {paused ? "Resume motion" : "Pause motion"}
        </button>
        <a href={`${repository}#start`} className="more">
          Get started <Icon name="out" />
        </a>
        <a href={repository} className="more">
          GitHub <Icon name="git" />
        </a>
      </div>
    </footer>
  );
}
