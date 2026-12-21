"use client";

import { useState } from "react";
import { Icon } from "@/components/Icon";
import { Kicker } from "@/components/Kicker";
import { AlbumAccess } from "./AlbumAccess";
import { ApplicationFile } from "./ApplicationFile";
import { applications, type ApplicationExample } from "./examples";
import "./applications.css";

interface ApplicationTableProps {
  selected: ApplicationExample;
  onSelect: (app: ApplicationExample) => void;
}

function ApplicationTable({ selected, onSelect }: ApplicationTableProps) {
  return (
    <div className="list">
      <div className="spread">
        <h3>Applications</h3>
        <span className="pill">Dashboard · Planned</span>
      </div>
      <table aria-label="Example dashboard, select an application to inspect">
        <thead>
          <tr>
            <th scope="col">Application</th>
            <th scope="col" className="version">
              Version
            </th>
            <th scope="col">Status</th>
            <th scope="col" className="updates">
              Updates
            </th>
            <th aria-hidden="true" />
          </tr>
        </thead>
        <tbody>
          {applications.map((app) => (
            <tr key={app.name}>
              <td>
                <button
                  className="row"
                  aria-pressed={selected.name === app.name}
                  aria-controls="app-details"
                  onClick={() => onSelect(app)}
                >
                  <span className="appicon">
                    <Icon name={app.icon} />
                  </span>
                  {app.title}
                </button>
              </td>
              <td className="version">{app.version}</td>
              <td>
                <span className="row status">
                  <i className="dot" data-status={app.status} />
                  {app.status}
                </span>
              </td>
              <td className="updates">{app.updates}</td>
              <td aria-hidden="true">
                <Icon name="arr" />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function Applications() {
  const [selected, setSelected] = useState(applications[0]);

  return (
    <section className="block wrap" id="apps" aria-labelledby="apps-title">
      <div className="head spread">
        <div>
          <Kicker number="04">Applications</Kicker>
          <h2 id="apps-title">Your apps, your rules.</h2>
        </div>
        <p>Choose which apps update themselves and which wait for you.</p>
      </div>
      <div className="board dash">
        <ApplicationTable selected={selected} onSelect={setSelected} />
        <div className="code" id="app-details">
          <i className={`model ${selected.model}`} aria-hidden="true" />
          <div aria-live="polite" aria-atomic="true">
            <h3>{selected.rule}</h3>
            <p>{selected.description}</p>
          </div>
          <ApplicationFile key={selected.name} app={selected} />
        </div>
      </div>
      <AlbumAccess />
    </section>
  );
}
