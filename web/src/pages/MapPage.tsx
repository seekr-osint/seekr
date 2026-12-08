import { useState } from "react";
import { Link } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { MapContainer, Marker, Popup, TileLayer } from "react-leaflet";
import { LocateFixed } from "lucide-react";
import { api, enc, errorMessage } from "../lib/api";
import type { MapData } from "../lib/types";
import { dotIcon, TILE_ATTRIBUTION, TILE_URL } from "../components/MiniMap";
import { Alert, Button, Loading, useToast } from "../components/ui";

export default function MapPage() {
  const q = useQuery({ queryKey: ["map"], queryFn: () => api.get<MapData>("/map") });
  const qc = useQueryClient();
  const toast = useToast();
  const [progress, setProgress] = useState<{ done: number; total: number } | null>(null);

  const geolocate = async () => {
    const pending = q.data?.pending ?? [];
    setProgress({ done: 0, total: pending.length });
    let failed = 0;
    for (let i = 0; i < pending.length; i++) {
      try {
        await api.post(`/items/${enc(pending[i].item_id)}/lookup`);
      } catch {
        failed++;
      }
      setProgress({ done: i + 1, total: pending.length });
    }
    setProgress(null);
    qc.invalidateQueries({ queryKey: ["map"] });
    qc.invalidateQueries({ queryKey: ["person"] });
    if (failed) toast(`${failed} lookup(s) failed`, true);
  };

  const points = q.data?.points ?? [];
  const center: [number, number] = points.length ? [points[0].latitude, points[0].longitude] : [30, 10];

  return (
    <div className="page full">
      <div className="toolbar">
        <h1 style={{ fontSize: "var(--fs-lg)" }}>Map</h1>
        <span className="muted small">IP addresses of all people, by approximate location.</span>
        <span className="spacer" />
        {q.data && q.data.pending.length > 0 && (
          <Button icon={<LocateFixed />} loading={!!progress} onClick={geolocate}>
            {progress ? `Locating ${progress.done}/${progress.total}` : `Locate ${q.data.pending.length} pending IP${q.data.pending.length === 1 ? "" : "s"}`}
          </Button>
        )}
      </div>
      {q.isLoading ? (
        <Loading />
      ) : q.isError ? (
        <div style={{ padding: 20 }}>
          <Alert tone="danger">{errorMessage(q.error)}</Alert>
        </div>
      ) : (
        <div className="map-canvas">
          <MapContainer center={center} zoom={points.length ? 4 : 2} style={{ height: "100%", minHeight: 400 }} worldCopyJump>
            <TileLayer url={TILE_URL} attribution={TILE_ATTRIBUTION} />
            {points.map((p) => (
              <Marker key={p.item_id} position={[p.latitude, p.longitude]} icon={dotIcon}>
                <Popup>
                  <div className="stack-sm" style={{ gap: 2 }}>
                    <Link to={`/people/${p.person_id}?tab=identifiers`}>
                      <strong>{p.person_name}</strong>
                    </Link>
                    <code>{p.ip}</code>
                    <span>{[p.city, p.country].filter(Boolean).join(", ")}</span>
                    {p.org && <span className="muted">{p.org}</span>}
                  </div>
                </Popup>
              </Marker>
            ))}
          </MapContainer>
        </div>
      )}
    </div>
  );
}
