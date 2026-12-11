import { Suspense, lazy, useEffect } from "react";
import { Navigate, Route, Routes } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./lib/api";
import type { Info } from "./lib/types";
import { Layout } from "./components/Layout";
import { Loading } from "./components/ui";
import { TOOLS } from "./lib/toolsRegistry";
import { Login } from "./pages/Login";
import { NotFound } from "./pages/NotFound";

const People = lazy(() => import("./pages/People"));
const PersonPage = lazy(() => import("./pages/person/PersonPage"));
const Organizations = lazy(() => import("./pages/Organizations"));
const OrganizationPage = lazy(() => import("./pages/OrganizationPage"));
const Cases = lazy(() => import("./pages/Cases"));
const CasePage = lazy(() => import("./pages/CasePage"));
const Alerts = lazy(() => import("./pages/Alerts"));
const Graph = lazy(() => import("./pages/Graph"));
const MapPage = lazy(() => import("./pages/MapPage"));
const Guide = lazy(() => import("./pages/Guide"));
const Desktop = lazy(() => import("./pages/Desktop"));
const SettingsPage = lazy(() => import("./pages/Settings"));
const ToolsIndex = lazy(() => import("./pages/tools/ToolsIndex"));

export function useInfo() {
  return useQuery({ queryKey: ["info"], queryFn: () => api.get<Info>("/info"), staleTime: 60_000, refetchInterval: 60_000 });
}

export function App() {
  const info = useInfo();
  const qc = useQueryClient();

  useEffect(() => {
    const onUnauthorized = () => qc.invalidateQueries({ queryKey: ["info"] });
    window.addEventListener("seekr:unauthorized", onUnauthorized);
    return () => window.removeEventListener("seekr:unauthorized", onUnauthorized);
  }, [qc]);

  if (info.isLoading) return <Loading />;
  if (info.isError) {
    return (
      <div className="login-wrap">
        <div className="card card-body">Cannot reach the seekr server. Is it running?</div>
      </div>
    );
  }
  const i = info.data!;
  if (i.auth_enabled && !i.user) return <Login setup={!!i.needs_setup} />;

  return (
    <Layout info={i}>
      <Suspense fallback={<Loading />}>
        <Routes>
          <Route path="/" element={<Navigate to="/people" replace />} />
          <Route path="/people" element={<People />} />
          <Route path="/people/:id" element={<PersonPage />} />
          <Route path="/cases" element={<Cases />} />
          <Route path="/cases/:id" element={<CasePage />} />
          <Route path="/alerts" element={<Alerts />} />
          <Route path="/organizations" element={<Organizations />} />
          <Route path="/organizations/:id" element={<OrganizationPage />} />
          <Route path="/graph" element={<Graph />} />
          <Route path="/map" element={<MapPage />} />
          <Route path="/tools" element={<ToolsIndex />} />
          {TOOLS.map((t) => (
            <Route key={t.id} path={`/tools/${t.id}`} element={<t.component />} />
          ))}
          <Route path="/guide" element={<Guide />} />
          <Route path="/desktop" element={<Desktop />} />
          <Route path="/settings" element={<SettingsPage />} />
          <Route path="*" element={<NotFound />} />
        </Routes>
      </Suspense>
    </Layout>
  );
}
