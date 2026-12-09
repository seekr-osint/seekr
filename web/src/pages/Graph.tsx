import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { Network as NetworkIcon } from "lucide-react";
import { DataSet, Network } from "vis-network/standalone";
import { api, errorMessage, mediaUrl } from "../lib/api";
import type { GraphData, Settings } from "../lib/types";
import { cssVar, resolvedTheme } from "../lib/theme";
import { Alert, Empty, Loading, Segmented } from "../components/ui";

const COLORS = {
  person: "--accent",
  sockpuppet: "--warning",
  organization: "--org",
  identifier: "--text-3",
};

export default function Graph() {
  const [scope, setScope] = useState<"shared" | "all">("shared");
  const [physics, setPhysics] = useState<boolean | null>(null);
  const settings = useQuery({ queryKey: ["settings"], queryFn: () => api.get<Settings>("/settings") });
  const graph = useQuery({
    queryKey: ["graph", scope],
    queryFn: () => api.get<GraphData>(`/graph${scope === "all" ? "?items=all" : ""}`),
  });
  const physicsOn = physics ?? settings.data?.graph_physics ?? true;
  const container = useRef<HTMLDivElement>(null);
  const network = useRef<Network | null>(null);
  const nav = useNavigate();

  const counts = useMemo(() => {
    const c = { people: 0, orgs: 0, ids: 0 };
    graph.data?.nodes.forEach((n) => (n.type === "organization" ? c.orgs++ : n.type === "identifier" ? c.ids++ : c.people++));
    return c;
  }, [graph.data]);

  useEffect(() => {
    if (!container.current || !graph.data || graph.data.nodes.length === 0) return;
    const color = (t: keyof typeof COLORS) => cssVar(COLORS[t]) || "#888";
    const text = cssVar("--text");
    const border = cssVar("--border-strong");
    const surface = cssVar("--surface");
    const nodes = new DataSet(
      graph.data.nodes.map((n) => {
        const base = {
          id: n.id,
          label: n.label,
          font: { color: text, size: n.type === "identifier" ? 11 : 13, face: "inherit" },
          color: { background: surface, border: color(n.type), highlight: { background: surface, border: color(n.type) } },
          borderWidth: 2,
        };
        if ((n.type === "person" || n.type === "sockpuppet") && n.avatar_id) {
          return { ...base, shape: "circularImage", image: mediaUrl(n.avatar_id), size: 22 };
        }
        if (n.type === "identifier") {
          return { ...base, shape: "box", margin: { top: 4, bottom: 4, left: 6, right: 6 }, title: n.kind };
        }
        return {
          ...base,
          shape: "dot",
          size: n.type === "organization" ? 14 : 16,
          color: { background: color(n.type), border: color(n.type), highlight: { background: color(n.type), border: text } },
        };
      }),
    );
    const edges = new DataSet(
      graph.data.edges.map((e, i) => ({
        id: i,
        from: e.from,
        to: e.to,
        label: e.type === "identifier" ? undefined : e.label,
        arrows: e.type === "relation" ? { to: { enabled: true, scaleFactor: 0.5 } } : undefined,
        dashes: e.type === "membership" ? true : e.type === "transaction" ? [2, 4] : false,
        width: e.type === "transaction" ? 2 : 1,
        color: e.type === "transaction" ? { color: cssVar("--success"), highlight: cssVar("--success") } : { color: border, highlight: color("person") },
        font: { color: cssVar("--text-2"), size: 10, strokeWidth: 3, strokeColor: surface, face: "inherit" },
        smooth: false,
      })),
    );
    const net = new Network(
      container.current,
      { nodes, edges },
      {
        physics: { enabled: physicsOn, stabilization: { iterations: 200 }, barnesHut: { springLength: 140, avoidOverlap: 0.2 } },
        interaction: { hover: true, tooltipDelay: 150 },
        layout: { improvedLayout: graph.data.nodes.length < 150 },
      },
    );
    net.on("doubleClick", (p) => {
      const id = p.nodes[0] as string | undefined;
      const n = graph.data!.nodes.find((x) => x.id === id);
      if (!n?.ref) return;
      if (n.type === "organization") nav(`/organizations/${n.ref}`);
      else if (n.type !== "identifier") nav(`/people/${n.ref}`);
    });
    network.current = net;
    return () => {
      net.destroy();
      network.current = null;
    };
    // physicsOn is applied separately below without rebuilding the network.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [graph.data, nav, resolvedTheme()]);

  useEffect(() => {
    network.current?.setOptions({ physics: { enabled: physicsOn } });
  }, [physicsOn]);

  return (
    <div className="page full">
      <div className="toolbar">
        <h1 style={{ fontSize: "var(--fs-lg)" }}>Graph</h1>
        <Segmented
          value={scope}
          onChange={setScope}
          options={[
            { id: "shared", label: "Shared identifiers" },
            { id: "all", label: "All identifiers" },
          ]}
        />
        <label className="row small" style={{ gap: 6 }}>
          <input type="checkbox" checked={physicsOn} onChange={(e) => setPhysics(e.target.checked)} />
          Physics
        </label>
        <span className="spacer" />
        <div className="legend">
          <span>
            <i style={{ background: "var(--accent)" }} />
            Person
          </span>
          <span>
            <i style={{ background: "var(--warning)" }} />
            Sock puppet
          </span>
          <span>
            <i style={{ background: "var(--org)" }} />
            Organization
          </span>
          <span>
            <i style={{ border: "2px solid var(--text-3)" }} />
            Identifier
          </span>
          <span title="Their wallets sent each other funds (from wallet lookups)">
            <i style={{ height: 0, width: 14, borderRadius: 0, borderTop: "2px dotted var(--success)" }} />
            Transactions
          </span>
          <span className="faint">
            {counts.people} people · {counts.orgs} orgs · {counts.ids} identifiers · double-click to open
          </span>
        </div>
      </div>
      {graph.isLoading ? (
        <Loading />
      ) : graph.isError ? (
        <div style={{ padding: 20 }}>
          <Alert tone="danger">{errorMessage(graph.error)}</Alert>
        </div>
      ) : graph.data!.nodes.length === 0 ? (
        <div className="graph-canvas">
          <Empty icon={<NetworkIcon />} title="Nothing to show yet">
            The graph shows people, organizations, their relations and identifiers that several people share.
          </Empty>
        </div>
      ) : (
        <div ref={container} className="graph-canvas" />
      )}
    </div>
  );
}
