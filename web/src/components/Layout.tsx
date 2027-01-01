import { useEffect, useState, type ReactNode } from "react";
import { NavLink, useLocation, useNavigate } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { Bell, BookOpen, Briefcase, Building, LayoutGrid, LogOut, Map, Menu, Settings, Share2, Users, Wrench } from "lucide-react";
import { api } from "../lib/api";
import type { Info } from "../lib/types";
import { TOOLS } from "../lib/toolsRegistry";
import { Button } from "./ui";

export function Layout({ info, children }: { info: Info; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const loc = useLocation();
  const nav = useNavigate();
  const qc = useQueryClient();
  useEffect(() => setOpen(false), [loc.pathname]);

  const logout = async () => {
    await api.post("/auth/logout");
    nav("/");
    // Reload the info first: without a user the app shows the login page.
    await qc.resetQueries({ queryKey: ["info"] });
    qc.removeQueries({ predicate: (q) => q.queryKey[0] !== "info" });
  };

  return (
    <div className="app">
      <aside className={open ? "sidebar open" : "sidebar"}>
        <NavLink to="/people" className="sidebar-brand">
          <img src="/seekr-icon.png" alt="" />
          seekr
        </NavLink>
        <nav className="nav">
          <NavLink to="/people">
            <Users /> People
          </NavLink>
          <NavLink to="/cases">
            <Briefcase /> Cases
          </NavLink>
          <NavLink to="/organizations">
            <Building /> Organizations
          </NavLink>
          <NavLink to="/graph">
            <Share2 /> Graph
          </NavLink>
          <NavLink to="/map">
            <Map /> Map
          </NavLink>
          <NavLink to="/alerts">
            <Bell /> Alerts
            {!!info.unread_alerts && <span className="nav-count">{info.unread_alerts}</span>}
          </NavLink>

          <div className="nav-section">Tools</div>
          {TOOLS.map((t) => (
            <NavLink key={t.id} to={`/tools/${t.id}`}>
              {t.icon} {t.label}
            </NavLink>
          ))}

          <div className="nav-section">Workspace</div>
          <NavLink to="/guide">
            <BookOpen /> Guide
          </NavLink>
          <NavLink to="/desktop">
            <LayoutGrid /> Desktop
          </NavLink>
          <NavLink to="/settings">
            <Settings /> Settings
          </NavLink>
        </nav>
        <div className="sidebar-footer">
          <span className="truncate">{info.user ? info.user.username : /^\d/.test(info.version.replace(/^v/, "")) ? `v${info.version.replace(/^v/, "")}` : info.version}</span>
          {info.user && <Button variant="ghost" size="sm" iconOnly icon={<LogOut />} title="Log out" onClick={logout} />}
        </div>
      </aside>
      <div className="main">
        <div className="topbar">
          <Button variant="ghost" iconOnly icon={<Menu />} onClick={() => setOpen(!open)} aria-label="Menu" />
          <img src="/seekr-icon.png" alt="" width={22} /> seekr
          <span className="spacer" />
          <NavLink to="/tools" className="btn ghost icon" aria-label="Tools">
            <Wrench />
          </NavLink>
        </div>
        <div className="content">{children}</div>
      </div>
    </div>
  );
}
