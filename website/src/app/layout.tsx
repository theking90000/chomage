import type { Metadata } from "next";
import { preload } from "react-dom";
import type { ReactNode } from "react";
import { MotionProvider } from "@/components/Motion";
import { homepage } from "@/lib/links";
import "./fonts.css";
import "./globals.css";

export const metadata: Metadata = {
  metadataBase: new URL(homepage),
  applicationName: "Chomage",
};

export default function RootLayout({ children }: { children: ReactNode }) {
  preload("/fonts/inter-tight/700.woff2", {
    as: "font",
    type: "font/woff2",
    crossOrigin: "anonymous",
  });

  return (
    <html lang="en">
      <body id="top">
        <MotionProvider>{children}</MotionProvider>
      </body>
    </html>
  );
}
