"use client";
import { useEffect, useRef, type ReactNode } from "react";
import { useMotion } from "@/components/Motion";
import { useDemo } from "@/hooks/useDemo";

export function Scene({
  children,
  className,
}: {
  children: ReactNode;
  className: string;
}) {
  const { ref, active } = useDemo<HTMLDivElement>();
  return (
    <div ref={ref} className={className} data-playing={active}>
      {children}
    </div>
  );
}

// Map the central part of a scene's trip through the viewport to [0,1].
export function ScrollScene({
  children,
  kind,
}: {
  children: ReactNode;
  kind: "outage" | "handover" | "assembly";
}) {
  const { paused } = useMotion();
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const node = ref.current;
    if (!node || paused) return;
    let frame = 0;
    function paint() {
      frame = 0;
      if (!node) return;
      const box = node.getBoundingClientRect();
      const p = Math.min(
        1,
        Math.max(
          0,
          0.5 +
            (innerHeight / 2 - box.top - box.height / 2) /
              (innerHeight * 0.52 + box.height * 0.24),
        ),
      );
      node.style.setProperty("--progress", String(p));
    }
    function schedule() {
      if (!frame) frame = requestAnimationFrame(paint);
    }
    paint();
    window.addEventListener("scroll", schedule, { passive: true });
    window.addEventListener("resize", schedule);
    return () => {
      cancelAnimationFrame(frame);
      window.removeEventListener("scroll", schedule);
      window.removeEventListener("resize", schedule);
      node.style.removeProperty("--progress");
    };
  }, [paused]);
  return (
    <div ref={ref} className={"storyScroll " + kind}>
      {children}
    </div>
  );
}
