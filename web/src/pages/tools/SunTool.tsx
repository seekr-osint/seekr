import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { MapContainer, Marker, Polyline, TileLayer, useMapEvents } from "react-leaflet";
import { api, errorMessage } from "../../lib/api";
import type { SunPos, SunResult } from "../../lib/types";
import { dotIcon, TILE_ATTRIBUTION, TILE_URL } from "../../components/MiniMap";
import { Alert, Card, Field, Loading } from "../../components/ui";
import { KV } from "../../components/results";
import { ToolPage } from "../../components/tool";

const localTZ = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
const today = () => new Date().toISOString().slice(0, 10);

function Picker({ onPick }: { onPick: (lat: number, lon: number) => void }) {
  useMapEvents({ click: (e) => onPick(e.latlng.lat, e.latlng.lng) });
  return null;
}

/** A point `meters` away from (lat, lon) in compass direction `deg`. */
function offset(lat: number, lon: number, deg: number, meters: number): [number, number] {
  const r = (deg * Math.PI) / 180;
  const dLat = (meters * Math.cos(r)) / 111_320;
  const dLon = (meters * Math.sin(r)) / (111_320 * Math.cos((lat * Math.PI) / 180));
  return [lat + dLat, lon + dLon];
}

export default function SunTool() {
  const [lat, setLat] = useState("48.8584");
  const [lon, setLon] = useState("2.2945");
  const [tz, setTz] = useState(localTZ);
  const [date, setDate] = useState(today());
  const [time, setTime] = useState("12:00");
  const [shadowAz, setShadowAz] = useState("");
  const [shadowRatio, setShadowRatio] = useState("");
  const la = parseFloat(lat);
  const lo = parseFloat(lon);
  const valid = Number.isFinite(la) && Number.isFinite(lo) && Math.abs(la) <= 90 && Math.abs(lo) <= 180;
  const query = useMemo(() => {
    const p = new URLSearchParams({ lat, lon, tz, date, time });
    if (shadowAz) p.set("shadow_azimuth", shadowAz);
    if (shadowRatio) p.set("shadow_ratio", shadowRatio);
    return p.toString();
  }, [lat, lon, tz, date, time, shadowAz, shadowRatio]);
  const q = useQuery({ queryKey: ["tool", "sun", query], queryFn: () => api.get<SunResult>("/tools/sun?" + query), enabled: valid && !!date, retry: false, placeholderData: (p) => p });
  const r = q.data;
  const at = r?.at;
  const fmt = (t?: string) => (t ? new Date(t).toLocaleTimeString([], { timeZone: r?.time_zone || tz, hour: "2-digit", minute: "2-digit" }) : "—");
  const deg = (v: number) => `${v.toFixed(1)}°`;
  const shadowLen = (p?: SunPos) => (p && p.elevation > 0 ? Math.min(p.shadow_ratio, 20) * 25 : 0);

  return (
    <ToolPage
      title="Sun & shadows"
      description="Where the sun stood at a place and time, and when shadows of a given direction and length occur. Use it to check when a photo could have been taken or whether a claimed time fits the shadows. Click the map to set the place."
    >
      <div className="grid-2" style={{ alignItems: "start" }}>
        <div className="card" style={{ height: 380, overflow: "hidden" }}>
          <MapContainer center={valid ? [la, lo] : [30, 10]} zoom={valid ? 15 : 2} style={{ height: "100%" }}>
            <TileLayer url={TILE_URL} attribution={TILE_ATTRIBUTION} />
            <Picker
              onPick={(a, b) => {
                setLat(a.toFixed(5));
                setLon(b.toFixed(5));
              }}
            />
            {valid && <Marker position={[la, lo]} icon={dotIcon} />}
            {valid && at && at.elevation > 0 && (
              <>
                <Polyline positions={[[la, lo], offset(la, lo, at.shadow_azimuth, shadowLen(at))]} pathOptions={{ color: "#333", weight: 4 }} />
                <Polyline positions={[[la, lo], offset(la, lo, at.azimuth, 60)]} pathOptions={{ color: "#f5a524", weight: 3, dashArray: "6 6" }} />
              </>
            )}
          </MapContainer>
        </div>
        <Card title="Place and time">
          <div className="stack-sm">
            <div className="row">
              <Field label="Latitude">
                <input className="input" value={lat} onChange={(e) => setLat(e.target.value)} />
              </Field>
              <Field label="Longitude">
                <input className="input" value={lon} onChange={(e) => setLon(e.target.value)} />
              </Field>
            </div>
            <div className="row">
              <Field label="Date">
                <input className="input" type="date" value={date} onChange={(e) => setDate(e.target.value)} />
              </Field>
              <Field label="Time">
                <input className="input" type="time" value={time} onChange={(e) => setTime(e.target.value)} />
              </Field>
            </div>
            <Field label="Time zone" hint="IANA name, e.g. Europe/Berlin">
              <input className="input" value={tz} onChange={(e) => setTz(e.target.value)} />
            </Field>
            <div className="row">
              <Field label="Shadow direction (°)" hint="Compass bearing the shadow points to; 0 = north, 90 = east">
                <input className="input" type="number" min={0} max={360} value={shadowAz} onChange={(e) => setShadowAz(e.target.value)} />
              </Field>
              <Field label="Shadow length ÷ object height" hint="Optional, e.g. 1.5">
                <input className="input" type="number" min={0} step="0.1" value={shadowRatio} onChange={(e) => setShadowRatio(e.target.value)} />
              </Field>
            </div>
          </div>
        </Card>
      </div>
      {q.isLoading && <Loading />}
      {q.isError && <Alert tone="danger">{errorMessage(q.error)}</Alert>}
      {r && (
        <div className="grid-2" style={{ alignItems: "start" }}>
          <Card title={`At ${time}`}>
            {at ? (
              <KV
                rows={[
                  ["Sun direction", deg(at.azimuth)],
                  ["Sun height", at.elevation > 0 ? deg(at.elevation) : `${deg(at.elevation)} (below the horizon)`],
                  ["Shadow direction", at.elevation > 0 ? deg(at.shadow_azimuth) : "—"],
                  ["Shadow length", at.elevation > 0 ? `${at.shadow_ratio.toFixed(2)} × object height` : "—"],
                  ["Sunrise", fmt(r.day.sunrise)],
                  ["Solar noon", `${fmt(r.day.noon.time)} (height ${deg(r.day.noon.elevation)})`],
                  ["Sunset", fmt(r.day.sunset)],
                ]}
              />
            ) : (
              <p className="muted">Enter a time.</p>
            )}
            <p className="small faint" style={{ marginTop: 8 }}>
              On the map: dark line = shadow, dashed line = towards the sun.
            </p>
          </Card>
          <Card title="Times that match the shadow">
            {!shadowAz ? (
              <p className="muted">Enter the shadow direction (and optionally its length) to find matching times on this day.</p>
            ) : r.day.matches.length === 0 ? (
              <p className="muted">No time on this day casts such a shadow. Try another date, or check the direction (shadows point away from the sun).</p>
            ) : (
              <div className="table-wrap">
                <table className="table">
                  <thead>
                    <tr>
                      <th>Time</th>
                      <th>Shadow direction</th>
                      <th>Length ÷ height</th>
                      <th>Deviation</th>
                    </tr>
                  </thead>
                  <tbody>
                    {r.day.matches.map((m) => (
                      <tr key={m.time}>
                        <td>{fmt(m.time)}</td>
                        <td>{deg(m.shadow_azimuth)}</td>
                        <td>{m.shadow_ratio.toFixed(2)}</td>
                        <td className="muted">{m.error.toFixed(1)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>
        </div>
      )}
    </ToolPage>
  );
}
