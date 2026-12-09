import { MapContainer, Marker, Popup, TileLayer, useMap } from "react-leaflet";
import L from "leaflet";
import { useEffect, type ReactNode } from "react";

// Leaflet's default marker images do not survive bundling; use a plain dot.
export const dotIcon = L.divIcon({
  className: "",
  html: '<span style="display:block;width:14px;height:14px;border-radius:50%;background:var(--accent);border:2px solid #fff;box-shadow:0 0 0 1px rgba(0,0,0,.35)"></span>',
  iconSize: [14, 14],
  iconAnchor: [7, 7],
});

// Tiles come through seekr (see the server's handleTile), not straight from OpenStreetMap.
export const TILE_URL = "/api/tiles/{z}/{x}/{y}";
export const TILE_ATTRIBUTION = '&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors';

function Recenter({ lat, lon }: { lat: number; lon: number }) {
  const map = useMap();
  useEffect(() => {
    map.setView([lat, lon]);
  }, [lat, lon, map]);
  return null;
}

export function MiniMap({ lat, lon, label }: { lat: number; lon: number; label?: ReactNode }) {
  return (
    <div className="card" style={{ height: 240, overflow: "hidden" }}>
      <MapContainer center={[lat, lon]} zoom={9} style={{ height: "100%" }} scrollWheelZoom={false}>
        <TileLayer url={TILE_URL} attribution={TILE_ATTRIBUTION} />
        <Marker position={[lat, lon]} icon={dotIcon}>
          {label && <Popup>{label}</Popup>}
        </Marker>
        <Recenter lat={lat} lon={lon} />
      </MapContainer>
    </div>
  );
}
