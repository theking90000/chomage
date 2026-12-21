export interface ApplicationExample {
  name: string;
  title: string;
  icon: "cloud" | "box";
  model: "retro" | "laptop" | "mini";
  version: string;
  registry: string;
  chart: string;
  message?: string;
  status: "Running" | "Starting";
  updates: "Automatic" | "Notify" | "Manual";
  rule: string;
  description: string;
}

export const applications: readonly ApplicationExample[] = [
  {
    name: "welcome",
    title: "Website",
    icon: "cloud",
    model: "retro",
    version: "1.0.0",
    registry: "chomage",
    chart: "charts/http",
    message: "Hello from Git",
    status: "Running",
    updates: "Automatic",
    rule: "Updates itself",
    description: "Install new versions as they arrive.",
  },
  {
    name: "journal",
    title: "Journal",
    icon: "box",
    model: "laptop",
    version: "2.1.0",
    registry: "example",
    chart: "charts/journal",
    status: "Running",
    updates: "Notify",
    rule: "Ask me first",
    description:
      "Tell me when an update is ready. I’ll choose when to install it.",
  },
  {
    name: "photos",
    title: "Photos",
    icon: "box",
    model: "mini",
    version: "1.4.0",
    registry: "example",
    chart: "charts/photos",
    status: "Starting",
    updates: "Manual",
    rule: "Manual updates",
    description: "Stay on this version until I change it.",
  },
];

export function exampleYaml(app: ApplicationExample) {
  const declaration = `apiVersion: chomage.dev/v1
kind: Application
metadata:
  name: ${app.name}
spec:
  package:
    registry: ${app.registry}
    name: ${app.chart}
  version: ${app.version}`;
  return app.message
    ? `${declaration}
  values:
    message: ${app.message}`
    : declaration;
}
