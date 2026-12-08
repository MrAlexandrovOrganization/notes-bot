(() => {
  const form = document.querySelector("[data-place-editor]");
  const L = window.L;
  if (!form || !L) return;

  const { latitude, longitude, radius } = form.elements;
  const prompt = form.querySelector("[data-place-map-prompt]");
  const panel = form.querySelector("[data-place-map-panel]");
  const mapElement = form.querySelector("[data-place-map]");
  const minRadius = Number(mapElement.dataset.minRadius);
  const maxRadius = Number(mapElement.dataset.maxRadius);
  const status = form.querySelector("[data-place-map-status]");
  prompt.hidden = false;

  function number(field) {
    const text = field.value.trim().replace(",", ".");
    return text ? Number(text) : NaN;
  }

  function coordinates() {
    const lat = number(latitude);
    const lng = number(longitude);
    if (Math.abs(lat) <= 90 && Math.abs(lng) <= 180) return L.latLng(lat, lng);
    return null;
  }

  prompt.querySelector("button").addEventListener("click", () => {
    prompt.hidden = true;
    panel.hidden = false;

    const map = L.map(mapElement, {
      attributionControl: false,
      maxBounds: [[-85.05112878, -180], [85.05112878, 180]],
      maxBoundsViscosity: 1,
      minZoom: 1,
      maxZoom: 19,
      scrollWheelZoom: false,
    });
    L.control.scale({ imperial: false }).addTo(map);
    let marker;
    let circle;

    function updateShape(point) {
      if (!point) {
        marker?.remove();
        circle?.remove();
        return;
      }

      if (!marker) {
        marker = L.marker(point, { alt: "Центр места", draggable: true });
        marker.on("drag", () => circle?.setLatLng(marker.getLatLng()));
        marker.on("dragend", () => choosePoint(marker.getLatLng()));
      }
      marker.setLatLng(point).addTo(map);

      const metres = number(radius);
      if (!(metres > 0 && metres >= minRadius && metres <= maxRadius)) {
        circle?.remove();
        return;
      }
      if (!circle) {
        circle = L.circle(point, { interactive: false, color: "#1c63b8", weight: 2, fillOpacity: 0.18 });
      }
      circle.setLatLng(point).setRadius(metres).addTo(map);
    }

    function choosePoint(point) {
      const { lat, lng } = point.wrap();
      latitude.value = lat.toFixed(7);
      longitude.value = lng.toFixed(7);
      updateShape(coordinates());
    }

    function showCoordinates() {
      const point = coordinates();
      updateShape(point);
      if (point && circle && map.hasLayer(circle)) {
        map.fitBounds(circle.getBounds(), { padding: [30, 30], maxZoom: 16 });
      } else if (point) {
        map.setView(point, 13);
      }
    }

    map.setView([24, 0], 2);
    if (coordinates()) showCoordinates();
    let failed = false;
    const tiles = L.tileLayer("/automations/places/tiles?z={z}&x={x}&y={y}", { noWrap: true, maxZoom: 19 });
    tiles.on("loading", () => { failed = false; });
    tiles.on("tileerror", () => { failed = true; });
    tiles.on("load", () => {
      status.textContent = failed ? "Не вся карта загрузилась. Координаты можно ввести вручную." : "";
    });
    tiles.addTo(map);
    map.on("click", (event) => choosePoint(event.latlng));
    form.querySelector("[data-place-map-center]").addEventListener("click", () => choosePoint(map.getCenter()));
    latitude.addEventListener("change", showCoordinates);
    longitude.addEventListener("change", showCoordinates);
    radius.addEventListener("input", () => updateShape(coordinates()));
    mapElement.focus({ preventScroll: true });
  }, { once: true });
})();
