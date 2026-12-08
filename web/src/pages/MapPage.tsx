import { useState } from "react";
import { Link } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { MapContainer, Marker, Popup, TileLayer } from "react-leaflet";
import { LocateFixed } from "lucide-react";
import L from "leaflet";
import { api, enc, errorMessage, mediaUrl } from "../lib/api";
import type { MapData } from "../lib/types";
import { dotIcon, TILE_ATTRIBUTION, TILE_URL } from "../components/MiniMap";
import { Alert, Button, Loading, useToast } from "../components/ui";

const coloredDot = (color: string, square = false) =>
  L.divIcon({
    className: "",
    html: `<span style="display:block;width:14px;height:14px;border-radius:${square ? "3px" : "50%"};background:${color};border:2px solid #fff;box-shadow:0 0 0 1px rgba(0,0,0,.35)"></span>`,
    iconSize: [14, 14],
    iconAnchor: [7, 7],
  });
const photoIcon = coloredDot("#e5484d", true);
const placeIcon = coloredDot("#30a46c");

type Layer = "ips" | "photos" | "places";

export default function MapPage() {
  const [layers, setLayers] = useState<Record<Layer, boolean>>({ ips: true, photos: true, places: true });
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
  const photos = q.data?.photos ?? [];
  const places = q.data?.places ?? [];
  const first = points[0] ?? photos[0] ?? places[0];
  const center: [number, number] = first ? [first.latitude, first.longitude] : [30, 10];
  const legend: { id: Layer; label: string; n: number; color: string }[] = [
    { id: "ips", label: "IP addresses", n: points.length, color: "var(--accent)" },
    { id: "photos", label: "Geotagged photos", n: photos.length, color: "#e5484d" },
    { id: "places", label: "Places", n: places.length, color: "#30a46c" },
  ];

  return (
    <div className="page full">
      <div className="toolbar">
        <h1 style={{ fontSize: "var(--fs-lg)" }}>Map</h1>
        <span className="muted small">IP locations, photos with GPS positions and places written as coordinates.</span>
        {legend.map((l) => (
          <label key={l.id} className="row small" style={{ gap: 4 }}>
            <input type="checkbox" checked={layers[l.id]} onChange={(e) => setLayers({ ...layers, [l.id]: e.target.checked })} />
            <span style={{ width: 10, height: 10, borderRadius: 5, background: l.color, display: "inline-block" }} />
            {l.label} ({l.n})
          </label>
        ))}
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
          <MapContainer center={center} zoom={first ? 4 : 2} style={{ height: "100%", minHeight: 400 }} worldCopyJump>
            <TileLayer url={TILE_URL} attribution={TILE_ATTRIBUTION} />
            {layers.ips && points.map((p) => (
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
            {layers.photos &&
              photos.map((p) => (
                <Marker key={p.media_id} position={[p.latitude, p.longitude]} icon={photoIcon}>
                  <Popup>
                    <div className="stack-sm" style={{ gap: 4 }}>
                      <img src={mediaUrl(p.media_id)} alt="" style={{ width: 200, maxHeight: 160, objectFit: "cover", borderRadius: 4 }} />
                      <Link to={`/people/${p.person_id}?tab=media`}>
                        <strong>{p.person_name}</strong>
                      </Link>
                      {p.caption && <span>{p.caption}</span>}
                      {p.taken && <span className="muted">Taken {p.taken}</span>}
                    </div>
                  </Popup>
                </Marker>
              ))}
            {layers.places &&
              places.map((p) => (
                <Marker key={p.item_id} position={[p.latitude, p.longitude]} icon={placeIcon}>
                  <Popup>
                    <div className="stack-sm" style={{ gap: 2 }}>
                      <Link to={`/people/${p.person_id}?tab=identifiers`}>
                        <strong>{p.person_name}</strong>
                      </Link>
                      <span>{p.label}</span>
                      <code>
                        {p.latitude.toFixed(5)}, {p.longitude.toFixed(5)}
                      </code>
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
