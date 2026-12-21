import type { Metadata } from "next";
import type { ReactNode } from "react";
import { MotionProvider } from "@/components/Motion";
import "./fonts.css";
import "./globals.css";

export const metadata: Metadata = {
  title: "Chomage — Your stack, in sync.",
  description:
    "Open-source personal infrastructure on Kubernetes. Explore how Chomage connects Talos machines, WireGuard networks and applications through Git.",
};

export default function RootLayout({ children }: { children: ReactNode }) {
  return (
    <html lang="en">
      <body id="top">
        <MotionProvider>{children}</MotionProvider>
      </body>
    </html>
  );
}
