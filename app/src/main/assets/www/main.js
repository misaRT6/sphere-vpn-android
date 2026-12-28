let allServers = [];
let subscriptions = [];
let favorites = {};
let appSettings = {
  mode: "tun",
  tunStack: "gvisor",
  routeMode: "all",
  remoteDns: "1.1.1.1",
  mixedPort: 2080,
  killSwitch: true,
  proxyProcesses: "",
  directProcesses: "",
  proxyDomains: "",
  directDomains: ""
};
let vpnStatus = {
  connected: false,
  activeId: "",
  server: null,
  mode: "tun",
  source: null,
  cascade: null,
  exit: null,
  isCascade: false,
  checkingExit: false,
  hasMmdb: false
};

let selectedCountryFilter = null;
let connectedSince = null;
let activeDrawerTab = "nodes";
let showFavoritesOnly = false;

// Готовые пресеты городов для быстрой ручной привязки локации узла
const GEO_PRESETS = [
  { label: "Россия — Москва (MOW)", code: "RU", country: "Russia", city: "Moscow", lat: 55.7558, lon: 37.6173 },
  { label: "Россия — Санкт-Петербург (LED)", code: "RU", country: "Russia", city: "Saint Petersburg", lat: 59.9343, lon: 30.3351 },
  { label: "Россия — Ростов-на-Дону (ROV)", code: "RU", country: "Russia", city: "Rostov-on-Don", lat: 47.2357, lon: 39.7015 },
  { label: "Россия — Екатеринбург (SVX)", code: "RU", country: "Russia", city: "Yekaterinburg", lat: 56.8389, lon: 60.6057 },
  { label: "Россия — Новосибирск (OVB)", code: "RU", country: "Russia", city: "Novosibirsk", lat: 55.0084, lon: 82.9357 },
  { label: "Германия — Франкфурт (FRA)", code: "DE", country: "Germany", city: "Frankfurt", lat: 50.1109, lon: 8.6821 },
  { label: "Нидерланды — Амстердам (AMS)", code: "NL", country: "Netherlands", city: "Amsterdam", lat: 52.3676, lon: 4.9041 },
  { label: "Финляндия — Хельсинки (HEL)", code: "FI", country: "Finland", city: "Helsinki", lat: 60.1699, lon: 24.9384 },
  { label: "Турция — Стамбул (IST)", code: "TR", country: "Turkey", city: "Istanbul", lat: 41.0082, lon: 28.9784 },
  { label: "Казахстан — Алматы (ALA)", code: "KZ", country: "Kazakhstan", city: "Almaty", lat: 43.2220, lon: 76.8512 },
  { label: "Швеция — Стокгольм (ARN)", code: "SE", country: "Sweden", city: "Stockholm", lat: 59.3293, lon: 18.0686 },
  { label: "Польша — Варшава (WAW)", code: "PL", country: "Poland", city: "Warsaw", lat: 52.2297, lon: 21.0122 },
  { label: "Великобритания — Лондон (LHR)", code: "GB", country: "United Kingdom", city: "London", lat: 51.5074, lon: -0.1278 },
  { label: "Франция — Париж (CDG)", code: "FR", country: "France", city: "Paris", lat: 48.8566, lon: 2.3522 },
  { label: "США — Нью-Йорк (JFK)", code: "US", country: "United States", city: "New York", lat: 40.7128, lon: -74.0060 },
  { label: "Япония — Токио (NRT)", code: "JP", country: "Japan", city: "Tokyo", lat: 35.6762, lon: 139.6503 },
  { label: "Сингапур (SIN)", code: "SG", country: "Singapore", city: "Singapore", lat: 1.3521, lon: 103.8198 }
];

// --- 1. Инициализация 3D-сцены и камеры (с резервным 2D-режимом при отсутствии WebGL/Three.js) ---
const container = document.getElementById("globe-container");
const tooltipEl = document.getElementById("globeTooltip");
const GLOBE_RADIUS = 5;

let hasWebGL = false;
let scene = null;
let camera = null;
let renderer = null;
let controls = { enableDamping: true, autoRotate: false, update() {} };
let globeGroup = null;
let bordersGroup = null;
let earthTexture = null;

const canvas = document.createElement("canvas");
canvas.width = 2048;
canvas.height = 1024;
const ctx = canvas.getContext("2d");

function drawBaseCanvasGrid() {
  ctx.fillStyle = "#0f1217";
  ctx.fillRect(0, 0, canvas.width, canvas.height);

  ctx.strokeStyle = "rgba(255, 255, 255, 0.035)";
  ctx.lineWidth = 1;
  for (let x = 0; x <= canvas.width; x += 64) {
    ctx.beginPath(); ctx.moveTo(x, 0); ctx.lineTo(x, canvas.height); ctx.stroke();
  }
  for (let y = 0; y <= canvas.height; y += 64) {
    ctx.beginPath(); ctx.moveTo(0, y); ctx.lineTo(canvas.width, y); ctx.stroke();
  }
}
drawBaseCanvasGrid();

function latLonToVector3(lat, lon, radius = GLOBE_RADIUS) {
  const phi = (90 - lat) * (Math.PI / 180);
  const theta = (lon + 180) * (Math.PI / 180);
  return new THREE.Vector3(
    -(radius * Math.sin(phi) * Math.cos(theta)),
    radius * Math.cos(phi),
    radius * Math.sin(phi) * Math.sin(theta)
  );
}

try {
  if (typeof THREE !== "undefined" && container) {
    scene = new THREE.Scene();
    const w = container.clientWidth || window.innerWidth;
    const h = container.clientHeight || window.innerHeight;
    const aspect = w / Math.max(1, h);
    camera = new THREE.PerspectiveCamera(28, aspect, 0.1, 1000);
    const initialZ = aspect < 0.85 ? Math.min(44, 22 / Math.max(0.46, aspect)) : 22;
    camera.position.set(0, aspect < 0.85 ? 5 : 6, initialZ);

    renderer = new THREE.WebGLRenderer({ antialias: true, alpha: true });
    renderer.setSize(w, h);
    renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
    container.appendChild(renderer.domElement);

    if (typeof THREE.OrbitControls === "function") {
      controls = new THREE.OrbitControls(camera, renderer.domElement);
      controls.enableDamping = true;
      controls.dampingFactor = 0.06;
      controls.enablePan = false;
      controls.minDistance = 6.0;
      controls.maxDistance = 54;
      controls.autoRotate = true;
      controls.autoRotateSpeed = 0.25;
    }

    globeGroup = new THREE.Group();
    globeGroup.rotation.y = -1.1;
    scene.add(globeGroup);

    earthTexture = new THREE.CanvasTexture(canvas);
    const earthGeo = new THREE.SphereGeometry(GLOBE_RADIUS, 72, 72);
    const earthMat = new THREE.MeshBasicMaterial({ map: earthTexture });
    globeGroup.add(new THREE.Mesh(earthGeo, earthMat));

    bordersGroup = new THREE.Group();
    globeGroup.add(bordersGroup);
    hasWebGL = true;
  }
} catch (err) {
  console.warn("WebGL/Three.js unavailable, falling back to 2D Flat map:", err);
  hasWebGL = false;
}

function fillRingOnCanvas(ring) {
  if (!ring || ring.length < 3) return;
  ctx.beginPath();
  let prevLon = ring[0][0];
  let unwrappedLon = prevLon;

  for (let i = 0; i < ring.length; i++) {
    const lon = ring[i][0];
    const lat = ring[i][1];

    let delta = lon - prevLon;
    if (delta > 180) delta -= 360;
    else if (delta < -180) delta += 360;
    unwrappedLon += delta;
    prevLon = lon;

    const x = ((unwrappedLon + 180) / 360) * canvas.width;
    const y = ((90 - lat) / 180) * canvas.height;
    if (i === 0) ctx.moveTo(x, y);
    else ctx.lineTo(x, y);
  }
  ctx.closePath();
  ctx.fill();
}

function add3DRingLine(ring, colorHex, opacity) {
  if (!hasWebGL || !bordersGroup || !ring || ring.length < 2) return;
  const pts = [];
  for (let i = 0; i < ring.length; i++) {
    pts.push(latLonToVector3(ring[i][1], ring[i][0], GLOBE_RADIUS + 0.006));
  }
  const geo = new THREE.BufferGeometry().setFromPoints(pts);
  const mat = new THREE.LineBasicMaterial({ color: colorHex, transparent: true, opacity });
  bordersGroup.add(new THREE.Line(geo, mat));
}

let cachedGeoFeatures = [];

fetch("https://raw.githubusercontent.com/nvkelso/natural-earth-vector/master/geojson/ne_110m_admin_0_countries.geojson")
  .then(r => r.json())
  .then(geo => {
    cachedGeoFeatures = geo.features || [];
    if (hasWebGL) {
      drawBaseCanvasGrid();
      ctx.fillStyle = "#19202a";

      geo.features.forEach(f => {
        const isRussia = f.properties && (f.properties.ISO_A2 === "RU" || f.properties.ADMIN === "Russia");
        const lineColor = isRussia ? 0x60a5fa : 0x3f495a;
        const lineOpacity = isRussia ? 0.85 : 0.55;

        const polys = f.geometry.type === "Polygon" ? [f.geometry.coordinates] : f.geometry.coordinates;
        polys.forEach(poly => {
          poly.forEach((ring, ringIdx) => {
            if (ringIdx === 0) {
              fillRingOnCanvas(ring);
            }
            add3DRingLine(ring, lineColor, lineOpacity);
          });
        });
      });

      if (earthTexture) earthTexture.needsUpdate = true;
    }
  })
  .catch(() => {});

// --- Темы глобуса и 2D Flat режим (для слабых GPU) ---
const GLOBE_THEMES = ["monolith", "cyberpunk", "blueprint", "flat2d"];
let currentThemeIdx = 0;
let flat2dReqId = null;
let flat2dPacketProgress = 0;

function setGlobeTheme(themeName) {
  const flatCanvas = document.getElementById("flat2d-canvas");
  const webglCanvas = renderer?.domElement;
  const btnTheme = document.getElementById("btnThemeToggle");

  document.body.classList.remove("theme-cyberpunk", "theme-blueprint");

  if (themeName === "flat2d" || !hasWebGL) {
    if (webglCanvas) webglCanvas.style.display = "none";
    if (flatCanvas) {
      flatCanvas.classList.remove("hidden");
      initFlat2DCanvas();
    }
    if (btnTheme) btnTheme.textContent = "тема: 2D Flat";
  } else {
    if (flatCanvas) flatCanvas.classList.add("hidden");
    if (flat2dReqId) {
      cancelAnimationFrame(flat2dReqId);
      flat2dReqId = null;
    }
    if (webglCanvas) webglCanvas.style.display = "block";

    if (themeName === "cyberpunk") {
      document.body.classList.add("theme-cyberpunk");
      applyThemeColors(0x110524, 0x1d0b38);
      if (btnTheme) btnTheme.textContent = "тема: Cyberpunk";
    } else if (themeName === "blueprint") {
      document.body.classList.add("theme-blueprint");
      applyThemeColors(0x06182c, 0x0f2d4e);
      if (btnTheme) btnTheme.textContent = "тема: Blueprint";
    } else {
      applyThemeColors(0x0f1217, 0x19202a);
      if (btnTheme) btnTheme.textContent = "тема: монолит";
    }
  }
}

function applyThemeColors(bgColor, polyColor) {
  ctx.fillStyle = "#" + bgColor.toString(16).padStart(6, "0");
  ctx.fillRect(0, 0, canvas.width, canvas.height);

  ctx.strokeStyle = "rgba(255, 255, 255, 0.035)";
  ctx.lineWidth = 1;
  for (let x = 0; x <= canvas.width; x += 64) {
    ctx.beginPath(); ctx.moveTo(x, 0); ctx.lineTo(x, canvas.height); ctx.stroke();
  }
  for (let y = 0; y <= canvas.height; y += 64) {
    ctx.beginPath(); ctx.moveTo(0, y); ctx.lineTo(canvas.width, y); ctx.stroke();
  }

  if (cachedGeoFeatures && cachedGeoFeatures.length > 0) {
    ctx.fillStyle = "#" + polyColor.toString(16).padStart(6, "0");
    cachedGeoFeatures.forEach(f => {
      const polys = f.geometry.type === "Polygon" ? [f.geometry.coordinates] : f.geometry.coordinates;
      polys.forEach(poly => {
        poly.forEach((ring, idx) => {
          if (idx === 0) fillRingOnCanvas(ring);
        });
      });
    });
  }
  if (earthTexture) earthTexture.needsUpdate = true;
}

function initFlat2DCanvas() {
  const flatCanvas = document.getElementById("flat2d-canvas");
  if (!flatCanvas) return;
  const flat2dCtx = flatCanvas.getContext("2d");

  function resizeFlat() {
    flatCanvas.width = flatCanvas.clientWidth;
    flatCanvas.height = flatCanvas.clientHeight;
  }
  resizeFlat();

  function project(lat, lon, w, h) {
    return {
      x: ((lon + 180) / 360) * w,
      y: ((90 - lat) / 180) * h
    };
  }

  function renderFlat2D() {
    if (flatCanvas.classList.contains("hidden")) return;
    const w = flatCanvas.width;
    const h = flatCanvas.height;

    flat2dCtx.fillStyle = "#080a11";
    flat2dCtx.fillRect(0, 0, w, h);

    // Сетка
    flat2dCtx.strokeStyle = "rgba(255, 255, 255, 0.03)";
    flat2dCtx.lineWidth = 1;
    for (let x = 0; x < w; x += 40) {
      flat2dCtx.beginPath(); flat2dCtx.moveTo(x, 0); flat2dCtx.lineTo(x, h); flat2dCtx.stroke();
    }
    for (let y = 0; y < h; y += 40) {
      flat2dCtx.beginPath(); flat2dCtx.moveTo(0, y); flat2dCtx.lineTo(w, y); flat2dCtx.stroke();
    }

    // Страны
    if (cachedGeoFeatures.length > 0) {
      flat2dCtx.fillStyle = "#121722";
      flat2dCtx.strokeStyle = "#252d3d";
      flat2dCtx.lineWidth = 0.8;

      cachedGeoFeatures.forEach(f => {
        const polys = f.geometry.type === "Polygon" ? [f.geometry.coordinates] : f.geometry.coordinates;
        polys.forEach(poly => {
          poly.forEach(ring => {
            if (ring.length < 2) return;
            flat2dCtx.beginPath();
            const p0 = project(ring[0][1], ring[0][0], w, h);
            flat2dCtx.moveTo(p0.x, p0.y);
            for (let i = 1; i < ring.length; i++) {
              const p = project(ring[i][1], ring[i][0], w, h);
              flat2dCtx.lineTo(p.x, p.y);
            }
            flat2dCtx.closePath();
            flat2dCtx.fill();
            flat2dCtx.stroke();
          });
        });
      });
    }

    // Серверы
    allServers.forEach(srv => {
      if (!srv.lat && !srv.lon) return;
      const pt = project(srv.lat, srv.lon, w, h);
      const isAct = vpnStatus.connected && vpnStatus.activeId === srv.id;
      flat2dCtx.beginPath();
      flat2dCtx.arc(pt.x, pt.y, isAct ? 5 : 3, 0, Math.PI * 2);
      flat2dCtx.fillStyle = isAct ? "#22c55e" : "#52525b";
      flat2dCtx.fill();
      if (isAct) {
        flat2dCtx.strokeStyle = "#86efac";
        flat2dCtx.lineWidth = 1.5;
        flat2dCtx.stroke();
      }
    });

    // Трассировка маршрута (Source -> Entry -> Exit)
    if (vpnStatus.connected && vpnStatus.cascade) {
      const src = vpnStatus.source || { lat: 55.75, lon: 37.61 };
      const node = vpnStatus.cascade;
      const ex = vpnStatus.isCascade && vpnStatus.exit ? vpnStatus.exit : node;

      const pSrc = project(src.lat, src.lon, w, h);
      const pNode = project(node.lat, node.lon, w, h);
      const pEx = project(ex.lat, ex.lon, w, h);

      flat2dCtx.beginPath();
      flat2dCtx.strokeStyle = "#22c55e";
      flat2dCtx.lineWidth = 2;
      flat2dCtx.setLineDash([4, 4]);
      flat2dCtx.moveTo(pSrc.x, pSrc.y);
      flat2dCtx.quadraticCurveTo((pSrc.x + pNode.x) / 2, Math.min(pSrc.y, pNode.y) - 35, pNode.x, pNode.y);
      if (pNode !== pEx) {
        flat2dCtx.quadraticCurveTo((pNode.x + pEx.x) / 2, Math.min(pNode.y, pEx.y) - 35, pEx.x, pEx.y);
      }
      flat2dCtx.stroke();
      flat2dCtx.setLineDash([]);

      // Анимированный пульсирующий пакет
      flat2dPacketProgress = (flat2dPacketProgress + 0.012) % 1;
      const t = flat2dPacketProgress;
      const qx = (1 - t) * (1 - t) * pSrc.x + 2 * (1 - t) * t * ((pSrc.x + pNode.x) / 2) + t * t * pNode.x;
      const qy = (1 - t) * (1 - t) * pSrc.y + 2 * (1 - t) * t * (Math.min(pSrc.y, pNode.y) - 35) + t * t * pNode.y;

      flat2dCtx.beginPath();
      flat2dCtx.arc(qx, qy, 4, 0, Math.PI * 2);
      flat2dCtx.fillStyle = "#86efac";
      flat2dCtx.shadowColor = "#22c55e";
      flat2dCtx.shadowBlur = 8;
      flat2dCtx.fill();
      flat2dCtx.shadowBlur = 0;
    }

    flat2dReqId = requestAnimationFrame(renderFlat2D);
  }

  if (!flat2dReqId) {
    flat2dReqId = requestAnimationFrame(renderFlat2D);
  }
}

document.getElementById("btnThemeToggle")?.addEventListener("click", () => {
  currentThemeIdx = (currentThemeIdx + 1) % GLOBE_THEMES.length;
  setGlobeTheme(GLOBE_THEMES[currentThemeIdx]);
});


// --- 2. Адаптивные маркеры и маршрутные дуги (1 линия для прямого, 2 для каскада) ---
const markersGroup = hasWebGL ? new THREE.Group() : null;
if (hasWebGL && globeGroup && markersGroup) {
  globeGroup.add(markersGroup);
}
let clickableMeshes = [];
let markerAnchorGroups = [];
let routeSegments = [];

function createFlatMarker(lat, lon, colorHex, coreRadius, hoverPayload) {
  const surfacePos = latLonToVector3(lat, lon, GLOBE_RADIUS + 0.015);
  const anchor = new THREE.Group();
  anchor.position.copy(surfacePos);
  anchor.lookAt(surfacePos.clone().multiplyScalar(2));

  const coreGeo = new THREE.CircleGeometry(coreRadius, 32);
  const coreMat = new THREE.MeshBasicMaterial({ color: colorHex, side: THREE.DoubleSide });
  anchor.add(new THREE.Mesh(coreGeo, coreMat));

  const ringGeo = new THREE.RingGeometry(coreRadius + 0.03, coreRadius + 0.055, 32);
  const ringMat = new THREE.MeshBasicMaterial({
    color: colorHex,
    side: THREE.DoubleSide,
    transparent: true,
    opacity: 0.9
  });
  anchor.add(new THREE.Mesh(ringGeo, ringMat));

  const hitGeo = new THREE.CircleGeometry(0.22, 16);
  const hitMat = new THREE.MeshBasicMaterial({ visible: false, side: THREE.DoubleSide });
  const hitMesh = new THREE.Mesh(hitGeo, hitMat);
  hitMesh.userData = { ...hoverPayload, anchor };
  anchor.add(hitMesh);

  markersGroup.add(anchor);
  clickableMeshes.push(hitMesh);
  markerAnchorGroups.push(anchor);

  return surfacePos;
}

function add3DArcSegment(startVec, endVec, lineColorHex, packetColorHex, startProgress = 0) {
  const dist = startVec.distanceTo(endVec);
  if (dist < 0.01) return;
  const arcHeight = Math.max(0.4, Math.min(2.4, dist * 0.44));
  const mid = startVec.clone().add(endVec).multiplyScalar(0.5).normalize().multiplyScalar(GLOBE_RADIUS + arcHeight);

  const curve = new THREE.QuadraticBezierCurve3(startVec, mid, endVec);
  const points = curve.getPoints(64);
  const arcGeo = new THREE.BufferGeometry().setFromPoints(points);
  const arcMat = new THREE.LineBasicMaterial({ color: lineColorHex, transparent: true, opacity: 0.85 });
  markersGroup.add(new THREE.Line(arcGeo, arcMat));

  const pktGeo = new THREE.SphereGeometry(0.044, 12, 12);
  const pktMat = new THREE.MeshBasicMaterial({ color: packetColorHex });
  const dotMesh = new THREE.Mesh(pktGeo, pktMat);
  markersGroup.add(dotMesh);

  routeSegments.push({ curve, dotMesh, progress: startProgress });
}

function rebuildGlobeMarkers() {
  if (!hasWebGL || !markersGroup) return;
  while (markersGroup.children.length > 0) {
    markersGroup.remove(markersGroup.children[0]);
  }
  clickableMeshes = [];
  markerAnchorGroups = [];
  routeSegments = [];

  // 1. Точка исходного IP пользователя (ISP — синяя)
  let sourceVec = null;
  if (vpnStatus.source && (vpnStatus.source.lat !== 0 || vpnStatus.source.lon !== 0)) {
    const src = vpnStatus.source;
    sourceVec = createFlatMarker(src.lat, src.lon, 0x38bdf8, 0.072, {
      hopInfo: {
        badge: "ISP (ИСХОДНЫЙ IPv4)",
        ip: "•••.•••.•••.•••",
        countryCode: src.countryCode,
        city: src.city || src.country
      }
    });
  }

  // 2. Все серверы из таблицы, сгруппированные по координатам
  const groups = {};
  allServers.forEach(srv => {
    const key = `${srv.countryCode}_${Math.round(srv.lat)}_${Math.round(srv.lon)}`;
    if (!groups[key]) {
      groups[key] = {
        country: srv.country,
        countryCode: srv.countryCode,
        city: srv.city,
        lat: srv.lat,
        lon: srv.lon,
        servers: []
      };
    }
    groups[key].servers.push(srv);
  });

  Object.values(groups).forEach(group => {
    const isActiveGroup = group.servers.some(s => s.id === vpnStatus.activeId && vpnStatus.connected);
    const activeColor = vpnStatus.isCascade ? 0xeab308 : 0x22c55e;
    const colorHex = isActiveGroup ? activeColor : 0xa1a1aa;
    createFlatMarker(group.lat, group.lon, colorHex, isActiveGroup ? 0.082 : 0.062, { group });
  });

  // 3. Отрисовка маршрута при активном подключении
  if (vpnStatus.connected && vpnStatus.cascade) {
    const casc = vpnStatus.cascade;

    // Если обнаружен реальный каскад (Entry IP != Exit IP) -> рисуем 2 линии
    if (vpnStatus.isCascade && vpnStatus.exit) {
      const ex = vpnStatus.exit;

      const cascadeVec = createFlatMarker(casc.lat, casc.lon, 0xeab308, 0.086, {
        hopInfo: {
          badge: "ENTRY (ВХОД КАСКАДА)",
          ip: casc.ip,
          countryCode: casc.countryCode,
          city: casc.city || casc.country
        }
      });

      const exitVec = createFlatMarker(ex.lat, ex.lon, 0x22c55e, 0.09, {
        hopInfo: {
          badge: "EXIT (ВЫХОДНОЙ IP)",
          ip: ex.ip,
          countryCode: ex.countryCode,
          city: ex.city || ex.country
        }
      });

      if (sourceVec) {
        add3DArcSegment(sourceVec, cascadeVec, 0xeab308, 0xfde047, 0.0);
      }
      add3DArcSegment(cascadeVec, exitVec, 0x22c55e, 0x86efac, 0.5);
    } else {
      // Если прямой сервер (Entry == Exit) -> рисуем только 1 зелёную линию без лишнего EXIT
      const nodeVec = createFlatMarker(casc.lat, casc.lon, 0x22c55e, 0.088, {
        hopInfo: {
          badge: "NODE (АКТИВНЫЙ УЗЕЛ)",
          ip: casc.ip,
          countryCode: casc.countryCode,
          city: casc.city || casc.country
        }
      });

      if (sourceVec) {
        add3DArcSegment(sourceVec, nodeVec, 0x22c55e, 0x86efac, 0.0);
      }
    }
  }
}

function updateRouteChainUI() {
  const srcEl = document.getElementById("hopSourceText");
  const nodeDot = document.getElementById("hopNodeDot");
  const nodeLabel = document.getElementById("hopNodeLabel");
  const cascEl = document.getElementById("hopCascadeText");
  const exitArrow = document.getElementById("hopExitArrow");
  const exitWrap = document.getElementById("hopExitWrap");
  const exitEl = document.getElementById("hopExitText");

  if (!srcEl || !cascEl) return;

  if (vpnStatus.source) {
    const src = vpnStatus.source;
    const isValidIp = /^\d{1,3}(\.\d{1,3}){3}$/.test(src.ip || "");
    const locSuffix = ` [${escapeHtml(src.countryCode)}, ${escapeHtml(src.city || src.country)}]`;
    if (isValidIp) {
      srcEl.innerHTML = `<span class="ip-spoiler" id="ispIpSpoiler" title="Наведите и нажмите, чтобы показать IP">${escapeHtml(src.ip)}</span>${locSuffix}`;
      const spoilerEl = document.getElementById("ispIpSpoiler");
      if (spoilerEl) {
        spoilerEl.addEventListener("click", () => {
          spoilerEl.classList.add("revealed");
        });
        spoilerEl.addEventListener("mouseleave", () => {
          spoilerEl.classList.remove("revealed");
        });
      }
    } else {
      srcEl.textContent = `${src.ip}${locSuffix}`;
    }
  } else {
    srcEl.textContent = "определение...";
  }

  if (!vpnStatus.connected || !vpnStatus.cascade) {
    if (nodeDot) nodeDot.className = "hop-dot dot-exit";
    if (nodeLabel) nodeLabel.textContent = "NODE:";
    cascEl.textContent = "--";
    cascEl.className = "hop-val muted";
    if (exitArrow) exitArrow.classList.add("hidden");
    if (exitWrap) exitWrap.classList.add("hidden");
    return;
  }

  const c = vpnStatus.cascade;
  const cText = `${c.ip} [${c.countryCode}, ${c.city || c.country}]`;

  if (vpnStatus.isCascade && vpnStatus.exit) {
    const ex = vpnStatus.exit;
    if (nodeDot) nodeDot.className = "hop-dot dot-cascade";
    if (nodeLabel) nodeLabel.textContent = "ENTRY:";
    cascEl.textContent = cText;
    cascEl.className = "hop-val ping-warn";

    if (exitArrow) exitArrow.classList.remove("hidden");
    if (exitWrap) exitWrap.classList.remove("hidden");
    if (exitEl) {
      exitEl.textContent = `${ex.ip} [${ex.countryCode}, ${ex.city || ex.country}]`;
      exitEl.className = "hop-val ping-ok";
    }
  } else {
    // Прямой сервер: ENTRY == EXIT -> плашку EXIT скрываем
    if (nodeDot) nodeDot.className = "hop-dot dot-exit";
    if (nodeLabel) nodeLabel.textContent = "NODE:";
    cascEl.textContent = vpnStatus.checkingExit ? `${cText} (проверка...)` : cText;
    cascEl.className = "hop-val ping-ok";

    if (exitArrow) exitArrow.classList.add("hidden");
    if (exitWrap) exitWrap.classList.add("hidden");
  }
}

// Формат протокола: Vless-xhttp-tls / VSM-wss-tls / JSON-AUTO (N)
function formatProtocolBadge(srv) {
  const rawProto = (srv.protocol || "vless").toLowerCase();
  if (rawProto === "auto_json") {
    const cnt = Array.isArray(srv.subNodes) ? srv.subNodes.length : 0;
    const eng = (srv.jsonEngine || srv.network || "auto").toUpperCase();
    return cnt > 0 ? `AUTO-${eng} (${cnt})` : `AUTO-${eng}`;
  }
  if (rawProto === "vsm" || rawProto === "rpn" || rawProto === "rutwis") {
    return "VSM-wss-tls";
  }
  const capProto = rawProto.charAt(0).toUpperCase() + rawProto.slice(1);
  const net = (srv.network || "tcp").toLowerCase();
  const sec = (srv.security || "none").toLowerCase();
  return `${capProto}-${net}-${sec}`;
}

// Компактные бейджи VSM v3/v4/v5 в списке серверов. Показываем только когда
// соответствующее поле реально задано в конфигурации узла.
function formatVsmBadges(srv) {
  const badges = [];
  if (srv.vsmPqPublicKey) badges.push({ label: "PQ-768", title: "PQ-гибридный handshake X25519+ML-KEM-768" });
  if (srv.vsmXhttpMode === "packet-up") badges.push({ label: "packet-up", title: "XHTTP packet-up" });
  if (srv.vsmFallbackCdns) badges.push({ label: "Multi-CDN", title: "Резервные CDN: " + srv.vsmFallbackCdns });
  if (srv.vsmShaperProfile) badges.push({ label: "Shaper·" + srv.vsmShaperProfile, title: "ML-DPI shaper: " + srv.vsmShaperProfile });
  if (srv.vsmCamouflagePresetFile) badges.push({ label: "Preset", title: "Пресет камуфляжа: " + srv.vsmCamouflagePresetFile });
  // VSM v5: ECH, браузерный профиль, H3 decoy, domain fronting, chaff.
  if (srv.vsmEchEnabled) badges.push({ label: "ECH", title: "Encrypted ClientHello (SNI шифруется целиком)" });
  if (srv.vsmBrowserProfile === "firefox135") badges.push({ label: "FF135", title: "Браузерный профиль Firefox 135" });
  if (srv.vsmBrowserProfile === "safari18") badges.push({ label: "Safari18", title: "Браузерный профиль Safari 18" });
  if (srv.vsmBrowserProfile === "random") badges.push({ label: "FP·random", title: "Случайный браузерный профиль (фиксируется на сессию)" });
  if (srv.vsmH3Decoy) badges.push({ label: "H3", title: "HTTP/3 (QUIC) decoy-запросы" });
  if (srv.vsmHostHeader) badges.push({ label: "Front", title: "Domain fronting: Host=" + srv.vsmHostHeader });
  if (srv.vsmBackgroundChaff) badges.push({ label: "Chaff", title: "Фоновые decoy-GET в простое" });
  return badges.map(b => `<span class="vsm-badge" title="${escapeHtml(b.title)}">${escapeHtml(b.label)}</span>`).join("");
}

function formatBytesSpeed(bytesPerSec) {
  if (!bytesPerSec || bytesPerSec < 1024) return `${bytesPerSec || 0} B/s`;
  const kb = bytesPerSec / 1024;
  if (kb < 1024) return `${kb.toFixed(1)} KB/s`;
  return `${(kb / 1024).toFixed(2)} MB/s`;
}

// --- 3. Клик, тултип и авто-масштабирование точек при зуме ---
if (hasWebGL && renderer && camera) {
  const raycaster = new THREE.Raycaster();
  const pointer = new THREE.Vector2();
  let downPos = { x: 0, y: 0 };
  let hoveredAnchor = null;

  renderer.domElement.addEventListener("pointerdown", e => {
    downPos = { x: e.clientX, y: e.clientY };
  });

  renderer.domElement.addEventListener("pointermove", e => {
    const rect = renderer.domElement.getBoundingClientRect();
    pointer.x = ((e.clientX - rect.left) / rect.width) * 2 - 1;
    pointer.y = -((e.clientY - rect.top) / rect.height) * 2 + 1;
    raycaster.setFromCamera(pointer, camera);

    const hits = raycaster.intersectObjects(clickableMeshes);
    if (hits.length > 0 && tooltipEl) {
      const data = hits[0].object.userData;
      hoveredAnchor = data.anchor;
      renderer.domElement.style.cursor = "pointer";

      if (data.hopInfo) {
        const h = data.hopInfo;
        tooltipEl.innerHTML = `<strong>${escapeHtml(h.badge)}</strong> :: ${escapeHtml(h.ip)} <span class="muted">[${escapeHtml(h.countryCode)}] ${escapeHtml(h.city)}</span>`;
      } else if (data.group) {
        const g = data.group;
        const validPings = g.servers.filter(s => s.ping > 0).map(s => s.ping);
        const minPing = validPings.length > 0 ? `${Math.min(...validPings)}ms` : "--";
        tooltipEl.innerHTML = `<strong>[${escapeHtml(g.countryCode)}] ${escapeHtml(g.city || g.country)}</strong> <span class="muted">| ${g.servers.length} узл. | min: ${minPing}</span>`;
      }

      tooltipEl.style.left = `${e.clientX + 14}px`;
      tooltipEl.style.top = `${e.clientY - 10}px`;
      tooltipEl.classList.remove("hidden");
    } else {
      hoveredAnchor = null;
      renderer.domElement.style.cursor = "grab";
      if (tooltipEl) tooltipEl.classList.add("hidden");
    }
  });

  renderer.domElement.addEventListener("pointerup", e => {
    if (Math.hypot(e.clientX - downPos.x, e.clientY - downPos.y) > 5) return;

    const rect = renderer.domElement.getBoundingClientRect();
    pointer.x = ((e.clientX - rect.left) / rect.width) * 2 - 1;
    pointer.y = -((e.clientY - rect.top) / rect.height) * 2 + 1;
    raycaster.setFromCamera(pointer, camera);

    const hits = raycaster.intersectObjects(clickableMeshes);
    if (hits.length > 0) {
      const { group } = hits[0].object.userData;
      if (group) {
        selectedCountryFilter = group.countryCode;
        controls.autoRotate = false;
        bottomSheet.classList.remove("collapsed");
        switchDrawerTab("nodes");
        renderServerTable();
      }
    }
  });

  function animate() {
    requestAnimationFrame(animate);

    const camDist = camera.position.length();
    const altitude = Math.max(0.85, camDist - GLOBE_RADIUS);
    const baseScale = THREE.MathUtils.clamp(altitude / 14.0, 0.13, 1.30);

    for (let i = 0; i < markerAnchorGroups.length; i++) {
      const anchor = markerAnchorGroups[i];
      const s = anchor === hoveredAnchor ? baseScale * 1.3 : baseScale;
      anchor.scale.setScalar(s);
    }

    for (let i = 0; i < routeSegments.length; i++) {
      const seg = routeSegments[i];
      seg.progress = (seg.progress + 0.0085) % 1;
      const pt = seg.curve.getPointAt(seg.progress);
      seg.dotMesh.position.copy(pt);
      const pulse = 1.0 + 0.35 * Math.sin(Date.now() * 0.009);
      seg.dotMesh.scale.setScalar(baseScale * pulse);
    }

    controls.update();
    renderer.render(scene, camera);
  }
  animate();

  window.addEventListener("resize", () => {
    if (!container) return;
    camera.aspect = container.clientWidth / Math.max(1, container.clientHeight);
    camera.updateProjectionMatrix();
    renderer.setSize(container.clientWidth, container.clientHeight);
  });
} else {
  setGlobeTheme("flat2d");
}

// --- 4. Достройка расширенных элементов интерфейса (если их нет в index.html) ---
function ensureExtendedUI() {
  // 1. Счётчик трафика и кнопка Speedtest в верхней панели
  const topbarLeft = document.querySelector(".topbar-left");
  if (topbarLeft && !document.getElementById("trafficBadge")) {
    const trBadge = document.createElement("span");
    trBadge.id = "trafficBadge";
    trBadge.className = "uptime-badge hidden";
    trBadge.style.color = "#a1a1aa";
    trBadge.textContent = "↓ 0 B/s  ↑ 0 B/s";
    topbarLeft.appendChild(trBadge);
  }

  const topbarRight = document.querySelector(".topbar-right");
  if (topbarRight && !document.getElementById("btnSpeedTest")) {
    const speedBtn = document.createElement("button");
    speedBtn.id = "btnSpeedTest";
    speedBtn.className = "btn";
    speedBtn.title = "Измерить реальную скорость через туннель (10 МБ)";
    speedBtn.textContent = "speedtest";
    topbarRight.insertBefore(speedBtn, topbarRight.firstChild);
  }

  // 2. Поля маршрутизации, Kill Switch, MMDB и Бэкапа в окне настроек
  const settingsContent = document.querySelector("#settingsModal .dialog-content");
  if (settingsContent && !document.getElementById("setKillSwitch")) {
    const extraBlock = document.createElement("div");
    extraBlock.innerHTML = `
      <div class="line-sep"></div>
      <div class="row-between" style="margin-bottom:8px;">
        <label style="display:flex;align-items:center;gap:6px;cursor:pointer;font-size:11px;">
          <input type="checkbox" id="setKillSwitch" checked />
          <span>Kill Switch (strict_route — блокировка трафика вне VPN при сбое)</span>
        </label>
        <span class="muted" id="mmdbStatusText" style="font-size:10px;">MMDB: проверка...</span>
      </div>

      <div class="grid-2">
        <div>
          <label class="field-label">Процессы через VPN (.exe через запятую)</label>
          <input type="text" id="setProxyProcs" placeholder="discord.exe, chrome.exe" />
        </div>
        <div>
          <label class="field-label">Процессы напрямую мимо VPN (.exe)</label>
          <input type="text" id="setDirectProcs" placeholder="cs2.exe, dota2.exe, steam.exe" />
        </div>
        <div>
          <label class="field-label">Домены через VPN</label>
          <input type="text" id="setProxyDomains" placeholder="openai.com, youtube.com" />
        </div>
        <div>
          <label class="field-label">Домены напрямую (обход)</label>
          <input type="text" id="setDirectDomains" placeholder="vk.com, yandex.ru, ozon.ru" />
        </div>
      </div>

      <div class="line-sep"></div>
      <div class="row-between">
        <div style="display:flex;gap:6px;">
          <button class="btn btn-sm" id="btnDownloadMMDB" title="Скачать точную офлайн-базу городов MaxMind GeoLite2 (~60 МБ)">⬇ База GeoLite2 (.mmdb)</button>
          <button class="btn btn-sm" id="btnExportBackup">Экспорт JSON</button>
          <button class="btn btn-sm" id="btnImportBackup">Импорт JSON</button>
        </div>
      </div>
    `;
    const saveRow = document.getElementById("btnSaveSettings")?.parentElement;
    if (saveRow) {
      settingsContent.insertBefore(extraBlock, saveRow);
    } else {
      settingsContent.appendChild(extraBlock);
    }
  }

  // 3. Модальное окно ручного изменения гео-координат узла
  if (!document.getElementById("geoEditModal")) {
    const modal = document.createElement("div");
    modal.id = "geoEditModal";
    modal.className = "overlay hidden";
    const optionsHtml = GEO_PRESETS.map((p, i) => `<option value="${i}">${p.label}</option>`).join("");
    modal.innerHTML = `
      <div class="dialog" style="max-width:420px;">
        <div class="dialog-head">
          <span>ЛОКАЦИЯ УЗЛА (РУЧНАЯ ПРИВЯЗКА)</span>
          <button class="btn-close" data-close="geoEditModal">×</button>
        </div>
        <div class="dialog-content">
          <input type="hidden" id="geoEditServerId" />
          <label class="field-label">Быстрый выбор города / хаба</label>
          <select id="geoPresetSelect">
            <option value="">-- Выберите из списка или введите ниже --</option>
            ${optionsHtml}
          </select>
          <div class="grid-2">
            <div>
              <label class="field-label">Код страны (ISO)</label>
              <input type="text" id="geoEditCode" placeholder="RU, DE, NL..." />
            </div>
            <div>
              <label class="field-label">Город</label>
              <input type="text" id="geoEditCity" placeholder="Rostov-on-Don" />
            </div>
            <div>
              <label class="field-label">Широта (Lat)</label>
              <input type="text" id="geoEditLat" placeholder="47.2357" />
            </div>
            <div>
              <label class="field-label">Долгота (Lon)</label>
              <input type="text" id="geoEditLon" placeholder="39.7015" />
            </div>
          </div>
          <div class="row-end" style="margin-top:8px;">
            <button class="btn btn-accent" id="btnSaveManualGeo">Сохранить точку</button>
          </div>
        </div>
      </div>
    `;
    document.body.appendChild(modal);
  }
}

ensureExtendedUI();

// --- 5. Управление вкладками УЗЛЫ / ЛОГ и таблицей ---
const bottomSheet = document.getElementById("bottomSheet");
const sheetToggle = document.getElementById("sheetToggle");
const btnResetFilter = document.getElementById("btnResetFilter");
const searchInput = document.getElementById("searchInput");
const tabNodesBtn = document.getElementById("tabNodesBtn");
const tabLogsBtn = document.getElementById("tabLogsBtn");
const nodesPanel = document.getElementById("nodesPanel");
const logsPanel = document.getElementById("logsPanel");
const btnPingAll = document.getElementById("btnPingAll");
const btnClearLogs = document.getElementById("btnClearLogs");
const logErrDot = document.getElementById("logErrDot");
const logConsole = document.getElementById("logConsole");

function switchDrawerTab(tab) {
  activeDrawerTab = tab;
  if (!nodesPanel || !logsPanel) return;

  if (tab === "logs") {
    tabLogsBtn?.classList.add("active");
    tabNodesBtn?.classList.remove("active");
    logsPanel.classList.remove("hidden");
    nodesPanel.classList.add("hidden");
    if (searchInput) searchInput.style.display = "none";
    if (btnPingAll) btnPingAll.style.display = "none";
    if (btnClearLogs) btnClearLogs.style.display = "inline-block";
    logErrDot?.classList.add("hidden");
    if (logConsole) logConsole.scrollTop = logConsole.scrollHeight;
  } else {
    tabNodesBtn?.classList.add("active");
    tabLogsBtn?.classList.remove("active");
    nodesPanel.classList.remove("hidden");
    logsPanel.classList.add("hidden");
    if (searchInput) searchInput.style.display = "inline-block";
    if (btnPingAll) btnPingAll.style.display = "inline-block";
    if (btnClearLogs) btnClearLogs.style.display = "none";
  }
}

tabNodesBtn?.addEventListener("click", () => {
  bottomSheet.classList.remove("collapsed");
  switchDrawerTab("nodes");
});

tabLogsBtn?.addEventListener("click", () => {
  bottomSheet.classList.remove("collapsed");
  switchDrawerTab("logs");
});

btnClearLogs?.addEventListener("click", () => {
  if (logConsole) logConsole.innerHTML = "";
});

sheetToggle?.addEventListener("click", () => {
  bottomSheet.classList.toggle("collapsed");
});

btnResetFilter?.addEventListener("click", e => {
  e.stopPropagation();
  selectedCountryFilter = null;
  controls.autoRotate = true;
  renderServerTable();
});

document.getElementById("btnFavFilter")?.addEventListener("click", e => {
  e.stopPropagation();
  showFavoritesOnly = !showFavoritesOnly;
  const btn = document.getElementById("btnFavFilter");
  if (btn) {
    btn.textContent = showFavoritesOnly ? "★ только избранные" : "★ все";
    btn.classList.toggle("btn-accent", showFavoritesOnly);
  }
  renderServerTable();
});

searchInput?.addEventListener("input", () => renderServerTable());

function appendLogLine(line, isErr = false) {
  if (!logConsole) return;
  const div = document.createElement("div");
  const lower = String(line).toLowerCase();
  const hasErr = isErr || lower.includes("[error]") || lower.includes("fatal") || lower.includes("failed");
  const hasWarn = lower.includes("[warn]") || lower.includes("warn");

  div.className = "log-line" + (hasErr ? " log-err" : hasWarn ? " log-warn" : "");
  const timeStr = new Date().toLocaleTimeString("ru-RU", { hour12: false });
  div.textContent = `[${timeStr}] ${line}`;
  logConsole.appendChild(div);
  logConsole.scrollTop = logConsole.scrollHeight;

  if (hasErr && activeDrawerTab !== "logs") {
    logErrDot?.classList.remove("hidden");
  }
}

function showToast(msg, isErr = false) {
  const box = document.getElementById("toastBox");
  if (!box) return;
  box.textContent = msg;
  box.className = "toast" + (isErr ? " toast-err" : "");
  box.classList.remove("hidden");
  clearTimeout(box._timer);
  box._timer = setTimeout(() => box.classList.add("hidden"), 3500);
}

function setSubsImportError(msg) {
  const el = document.getElementById("subsImportError");
  if (!el) return;
  if (!msg) {
    el.textContent = "";
    el.classList.add("hidden");
  } else {
    el.textContent = msg;
    el.classList.remove("hidden");
  }
}

function finalizeImportUI(toastMsg) {
  setSubsImportError("");
  const rawInp = document.getElementById("rawLinksInput");
  const urlInp = document.getElementById("subUrlInput");
  const nameInp = document.getElementById("subNameInput");
  if (rawInp) rawInp.value = "";
  if (urlInp) urlInp.value = "";
  if (nameInp) nameInp.value = "";

  document.getElementById("subsModal")?.classList.add("hidden");
  renderSubscriptionsList();
  rebuildGlobeMarkers();
  renderServerTable();
  if (!hasWebGL && typeof initFlat2DCanvas === "function") {
    initFlat2DCanvas();
  }
  bottomSheet.classList.remove("collapsed");
  switchDrawerTab("nodes");
  showToast(toastMsg);
}

// Универсальная функция импорта из буфера / текста (ключи, Base64, Clash, JSON, WireGuard conf, подписки по URL)
async function processImportText(rawText, customSubName = "") {
  setSubsImportError("");
  if (!rawText || !rawText.trim()) {
    const msg = "Буфер обмена или поле ввода пусты";
    setSubsImportError("[!] " + msg);
    showToast("[!] " + msg, true);
    return false;
  }
  let text = rawText.trim().replace(/^["'<]+|["'>]+$/g, "").trim();

  if (!window.go?.main?.App) {
    const msg = "Wails Backend не подключен";
    setSubsImportError("[!] " + msg);
    showToast("[!] Ошибка: " + msg, true);
    return false;
  }

  const subName = (customSubName || "").trim() || "Подписка";
  showToast("[i] Импорт данных...");

  // 1. Проверяем, является ли ввод HTTP/HTTPS ссылкой на подписку
  const isHttpUrl = /^https?:\/\/\S+$/i.test(text);

  if (isHttpUrl) {
    try {
      const prevCount = allServers.length;
      const res = await window.go.main.App.AddSubscription(subName, text);
      if (res && Array.isArray(res.servers)) {
        allServers = res.servers;
        subscriptions = res.subscriptions || subscriptions;
      } else {
        allServers = await window.go.main.App.AddLinks(text);
      }
      const added = Math.max(0, allServers.length - prevCount);
      finalizeImportUI(`[✓] Подписка добавлена (+${added} узл., всего ${allServers.length})`);
      return true;
    } catch (err) {
      const errText = String(err?.message || err);
      setSubsImportError("Ошибка загрузки подписки: " + errText);
      appendLogLine(`[ERROR] Ошибка импорта подписки: ${errText}`, true);
      showToast(`[!] Ошибка подписки: ${errText}`, true);
      return false;
    }
  }

  // 2. Пробуем AddLinks (vless, vmess, hy2, wg/awg, conf, clash yaml, sing-box json, base64, sherme://)
  try {
    const prevCount = allServers.length;
    allServers = await window.go.main.App.AddLinks(text) || [];
    const added = Math.max(0, allServers.length - prevCount);
    finalizeImportUI(`[+] Добавлено узлов: ${added}`);
    return true;
  } catch (err) {
    // 3. Если AddLinks не сработал, проверим, нет ли внутри текста URL подписки
    const match = text.match(/https?:\/\/[^\s"'<>]+/i);
    if (match) {
      try {
        const prevCount = allServers.length;
        const res = await window.go.main.App.AddSubscription(subName, match[0]);
        allServers = res.servers || [];
        subscriptions = res.subscriptions || [];
        const added = Math.max(0, allServers.length - prevCount);
        finalizeImportUI(`[✓] Подписка добавлена (+${added} узл.)`);
        return true;
      } catch (subErr) {
        const errText = String(subErr?.message || subErr);
        setSubsImportError("Ошибка подписки: " + errText);
        appendLogLine(`[ERROR] Импорт подписки: ${errText}`, true);
        showToast(`[!] Ошибка подписки: ${errText}`, true);
        return false;
      }
    }

    const errText = String(err?.message || err);
    setSubsImportError("Не удалось импортировать: " + errText);
    appendLogLine(`[ERROR] Импорт: ${errText}`, true);
    showToast(`[!] Ошибка импорта: ${errText}`, true);
    return false;
  }
}

let lastPasteHandledAt = 0;

// Быстрая вставка ключей и подписок через Ctrl+V на главном экране (вне полей ввода)
window.addEventListener("paste", async e => {
  const active = document.activeElement;
  const tag = active?.tagName;
  if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return;

  const clip = (e.clipboardData || window.clipboardData);
  const text = clip ? clip.getData("text") : "";
  if (!text || !text.trim()) return;

  lastPasteHandledAt = Date.now();
  e.preventDefault();
  await processImportText(text);
});

// Резервный перехват Ctrl+V / Ctrl+М (русская раскладка) только если событие paste не сработало
window.addEventListener("keydown", e => {
  if ((e.ctrlKey || e.metaKey) && (e.key === "v" || e.key === "V" || e.key === "м" || e.key === "М")) {
    const active = document.activeElement;
    const tag = active?.tagName;
    if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return;

    setTimeout(async () => {
      if (Date.now() - lastPasteHandledAt < 250) return;
      if (navigator.clipboard?.readText) {
        try {
          const text = await navigator.clipboard.readText();
          if (text && text.trim()) {
            lastPasteHandledAt = Date.now();
            await processImportText(text);
          }
        } catch (_) {}
      }
    }, 40);
  }
});

// Кнопка ⚡ auto: выбирает самый быстрый узел
document.getElementById("btnQuickBest")?.addEventListener("click", async () => {
  if (allServers.length === 0) {
    appendLogLine("[WARN] Нет добавленных узлов для автоподключения");
    bottomSheet.classList.remove("collapsed");
    switchDrawerTab("logs");
    return;
  }
  showToast("[...] Поиск самого быстрого узла...");
  if (window.go?.main?.App) {
    allServers = await window.go.main.App.PingAllServers();
  }
  const reachable = allServers.filter(s => s.ping > 0).sort((a, b) => a.ping - b.ping);
  const best = reachable[0] || allServers[0];
  if (best) {
    await callBackendConnect(best.id);
  }
});

// Кнопка Speedtest
document.getElementById("btnSpeedTest")?.addEventListener("click", async () => {
  if (!vpnStatus.connected) {
    showToast("[!] Сначала подключитесь к узлу", true);
    return;
  }
  showToast("[...] Замер скорости (10 МБ)...");
  try {
    const mbps = await window.go.main.App.RunSpeedTest();
    showToast(`[SPEED] Скорость канала: ${mbps} Мбит/с`);
  } catch (err) {
    showToast("[!] Ошибка спидтеста (см. ЛОГ)", true);
  }
});

function renderServerTable() {
  const tbody = document.getElementById("serverTableBody");
  const titleEl = document.getElementById("sheetTitle");
  const countEl = document.getElementById("serverCountBadge");
  if (!tbody) return;

  const q = (searchInput?.value || "").trim().toLowerCase();

  const filtered = allServers
    .filter(s => {
      if (showFavoritesOnly && !favorites[s.id]) return false;
      if (selectedCountryFilter && s.countryCode !== selectedCountryFilter) return false;
      const protoFormatted = formatProtocolBadge(s).toLowerCase();
      if (q && !(`${s.name} ${s.country} ${s.city} ${protoFormatted} ${s.server}`).toLowerCase().includes(q)) return false;
      return true;
    })
    .sort((a, b) => {
      const favA = favorites[a.id] ? 1 : 0;
      const favB = favorites[b.id] ? 1 : 0;
      if (favA !== favB) return favB - favA;
      return 0;
    });

  if (selectedCountryFilter) {
    if (titleEl) titleEl.textContent = `ЛОКАЦИЯ: ${selectedCountryFilter}`;
    btnResetFilter?.classList.remove("hidden");
  } else {
    if (titleEl) titleEl.textContent = "УЗЛЫ";
    btnResetFilter?.classList.add("hidden");
  }

  if (countEl) countEl.textContent = `[${filtered.length}]`;
  if (!vpnStatus.connected) {
    const mqbTitle = document.getElementById("mqbNodeTitle");
    const mqbSub = document.getElementById("mqbNodeSub");
    const mqbBtn = document.getElementById("mqbActionBtn");
    if (mqbTitle) mqbTitle.textContent = allServers.length > 0 ? `Узлов готово: ${allServers.length}` : "Нет узлов";
    if (mqbSub) mqbSub.textContent = allServers.length > 0 ? "Нажмите для списка или ⚡ Авто" : "Добавьте профиль или подписку";
    if (mqbBtn) mqbBtn.textContent = allServers.length > 0 ? "⚡ Авто" : "+ Добавить";
  }
  tbody.innerHTML = "";

  filtered.forEach(srv => {
    const isConnected = vpnStatus.connected && vpnStatus.activeId === srv.id;
    const isFav = !!favorites[srv.id];
    const tr = document.createElement("tr");
    tr.className = "node-row" + (isConnected ? " active-row" : "");

    let pingHtml = `<span class="muted">--</span>`;
    if (srv.ping > 0) {
      const cls = srv.ping < 90 ? "ping-ok" : srv.ping < 190 ? "ping-warn" : "ping-err";
      pingHtml = `<span class="${cls}">${srv.ping}ms</span>`;
    } else if (srv.ping === -1) {
      pingHtml = `<span class="ping-err">timeout</span>`;
    }

    const protoLabel = formatProtocolBadge(srv);

    tr.innerHTML = `
      <td style="text-align:center;">
        <span style="cursor:pointer;color:${isFav ? "#eab308" : "#52525b"};font-size:14px;" data-action="fav" data-id="${srv.id}" title="В избранное">${isFav ? "★" : "☆"}</span>
      </td>
      <td>
        <span class="muted">[${escapeHtml(srv.countryCode)}]</span> ${escapeHtml(srv.city || srv.country)}
        <button class="btn-inline" data-action="geofix" data-id="${srv.id}" title="Изменить город/координаты вручную" style="margin-left:4px;">✎</button>
      </td>
      <td>
        ${escapeHtml(srv.name)}${formatVsmBadges(srv)}
      </td>
      <td><span class="tag-proto">${escapeHtml(protoLabel)}</span></td>
      <td>${pingHtml}</td>
      <td style="text-align:right;white-space:nowrap;">
        <button class="btn btn-sm" data-action="cdn" data-id="${srv.id}" title="Тест CDN: замер и выбор самого быстрого">CDN</button>
        <button class="btn btn-sm" data-action="qr" data-id="${srv.id}" title="Показать QR-код для телефона">QR</button>
        <button class="btn btn-sm ${isConnected ? "btn-danger" : "btn-accent"}" data-action="toggle" data-id="${srv.id}">
          ${isConnected ? "stop" : "connect"}
        </button>
        <button class="btn btn-sm" data-action="delete" data-id="${srv.id}" title="Удалить узел">×</button>
      </td>
    `;
    tbody.appendChild(tr);
  });
}

document.getElementById("serverTableBody")?.addEventListener("click", async e => {
  const target = e.target.closest("[data-action]");
  if (!target) return;
  const id = target.getAttribute("data-id");
  const action = target.getAttribute("data-action");

  if (action === "toggle") {
    if (vpnStatus.connected && vpnStatus.activeId === id) {
      await callBackendDisconnect();
    } else {
      await callBackendConnect(id);
    }
  } else if (action === "delete") {
    if (window.go?.main?.App) {
      allServers = await window.go.main.App.DeleteServer(id);
    }
    rebuildGlobeMarkers();
    renderServerTable();
  } else if (action === "fav") {
    if (window.go?.main?.App) {
      favorites = await window.go.main.App.ToggleFavorite(id);
      renderServerTable();
    }
  } else if (action === "geofix") {
    openManualGeoModal(id);
  } else if (action === "qr") {
    openQrModal(id);
  } else if (action === "cdn") {
    await runCdnBenchmark(id);
  }
});

// Модальное окно QR-кода
async function openQrModal(serverId) {
  const srv = allServers.find(s => s.id === serverId);
  if (!srv) return;

  let uri = "";
  if (window.go?.main?.App?.GetServerURI) {
    try {
      uri = await window.go.main.App.GetServerURI(srv.id);
    } catch (e) {}
  }
  if (!uri) {
    uri = srv.rawUri || ((srv.protocol === "vsm" || srv.protocol === "rpn")
      ? `vsm://${srv.password || srv.uuid || ""}@${srv.server}:${srv.port}?pub=${encodeURIComponent(srv.publicKey || "")}&baseUrl=${encodeURIComponent(srv.vsmBaseUrl || "")}#${encodeURIComponent(srv.name)}`
      : `vless://${srv.uuid}@${srv.server}:${srv.port}#${encodeURIComponent(srv.name)}`);
  }

  const modal = document.getElementById("qrModal");
  const title = document.getElementById("qrModalTitle");
  const remark = document.getElementById("qrNodeRemark");
  const linkText = document.getElementById("qrLinkText");
  const container = document.getElementById("qrCodeContainer");

  if (title) title.textContent = `QR-КОД: ${srv.name}`;
  if (remark) remark.textContent = `${formatProtocolBadge(srv)} :: ${srv.city || srv.country || srv.server}`;
  if (linkText) linkText.value = uri;

  if (container) {
    if (window.ShermeQR?.generateSVG) {
      container.innerHTML = window.ShermeQR.generateSVG(uri, 260);
    } else {
      container.innerHTML = `<div style="padding:20px;color:#71717a;">QR генератор недоступен</div>`;
    }
  }

  if (modal) modal.classList.remove("hidden");
}

document.getElementById("btnCopyQrLink")?.addEventListener("click", async () => {
  const text = document.getElementById("qrLinkText")?.value;
  if (text) {
    await navigator.clipboard.writeText(text);
    showToast("[✓] Ключ подключения скопирован в буфер");
  }
});

// Ручная правка координат узла
function openManualGeoModal(serverId) {
  const srv = allServers.find(s => s.id === serverId);
  if (!srv) return;
  document.getElementById("geoEditServerId").value = srv.id;
  document.getElementById("geoEditCode").value = srv.countryCode || "RU";
  const countryEl = document.getElementById("geoEditCountry");
  if (countryEl) countryEl.value = srv.country || "";
  document.getElementById("geoEditCity").value = srv.city || "";
  document.getElementById("geoEditLat").value = srv.lat || 55.7558;
  document.getElementById("geoEditLon").value = srv.lon || 37.6173;
  const selEl = document.getElementById("geoPresetSelect");
  if (selEl) selEl.value = "";
  document.getElementById("geoEditModal")?.classList.remove("hidden");
}

document.getElementById("geoPresetSelect")?.addEventListener("change", e => {
  const idx = e.target.value;
  if (idx === "") return;
  const p = GEO_PRESETS[Number(idx)];
  if (!p) return;
  document.getElementById("geoEditCode").value = p.code;
  const countryEl = document.getElementById("geoEditCountry");
  if (countryEl) countryEl.value = p.country;
  document.getElementById("geoEditCity").value = p.city;
  document.getElementById("geoEditLat").value = p.lat;
  document.getElementById("geoEditLon").value = p.lon;
});

document.getElementById("geoPresetChips")?.addEventListener("click", e => {
  const btn = e.target.closest("[data-preset]");
  if (!btn) return;
  const parts = (btn.getAttribute("data-preset") || "").split("|");
  if (parts.length < 5) return;
  document.getElementById("geoEditCode").value = parts[0];
  const countryEl = document.getElementById("geoEditCountry");
  if (countryEl) countryEl.value = parts[1];
  document.getElementById("geoEditCity").value = parts[2];
  document.getElementById("geoEditLat").value = parts[3];
  document.getElementById("geoEditLon").value = parts[4];
});

document.getElementById("btnSaveManualGeo")?.addEventListener("click", async () => {
  const id = document.getElementById("geoEditServerId").value;
  const code = document.getElementById("geoEditCode").value.trim().toUpperCase() || "RU";
  const country = document.getElementById("geoEditCountry")?.value.trim() || code;
  const city = document.getElementById("geoEditCity").value.trim() || "Custom";
  const lat = parseFloat(document.getElementById("geoEditLat").value) || 55.7558;
  const lon = parseFloat(document.getElementById("geoEditLon").value) || 37.6173;

  if (window.go?.main?.App) {
    allServers = await window.go.main.App.SetManualGeo(id, code, country, city, lat, lon);
    rebuildGlobeMarkers();
    renderServerTable();
    showToast(`[✓] Координаты узла обновлены: [${code}] ${city}`);
  }
  document.getElementById("geoEditModal")?.classList.add("hidden");
});

// Таймер аптайма
setInterval(() => {
  const badge = document.getElementById("uptimeBadge");
  if (!badge) return;
  if (!vpnStatus.connected || !connectedSince) {
    badge.classList.add("hidden");
    return;
  }
  const sec = Math.floor((Date.now() - connectedSince) / 1000);
  const h = String(Math.floor(sec / 3600)).padStart(2, "0");
  const m = String(Math.floor((sec % 3600) / 60)).padStart(2, "0");
  const s = String(sec % 60).padStart(2, "0");
  badge.textContent = `${h}:${m}:${s}`;
  badge.classList.remove("hidden");
}, 1000);

function updateTopbarStatus() {
  const dot = document.getElementById("statusDot");
  const badge = document.getElementById("statusBadge");
  const btnDisc = document.getElementById("btnMainDisconnect");
  const trBadge = document.getElementById("trafficBadge");
  const mmdbText = document.getElementById("mmdbStatusText");
  const mmdbBtn = document.getElementById("btnMmdbStatus");

  if (mmdbBtn) {
    if (vpnStatus.hasMmdb) {
      mmdbBtn.textContent = "MMDB: OK";
      mmdbBtn.classList.add("btn-accent");
    } else {
      mmdbBtn.textContent = "MMDB: API";
      mmdbBtn.classList.remove("btn-accent");
    }
  }

  if (mmdbText) {
    mmdbText.textContent = vpnStatus.hasMmdb ? "MMDB: подключена (локально)" : "MMDB: не скачана (онлайн API)";
    mmdbText.style.color = vpnStatus.hasMmdb ? "#22c55e" : "#71717a";
  }

  const hudNodeName = document.getElementById("hudNodeName");
  const hudPing = document.getElementById("hudPing");
  const hudDownSpeed = document.getElementById("hudDownSpeed");
  const hudUpSpeed = document.getElementById("hudUpSpeed");
  const hudBtnDisc = document.getElementById("hudBtnDisconnect");

  const mqbDot = document.getElementById("mqbDot");
  const mqbNodeTitle = document.getElementById("mqbNodeTitle");
  const mqbNodeSub = document.getElementById("mqbNodeSub");
  const mqbActionBtn = document.getElementById("mqbActionBtn");
  const isCompactViewport = window.innerWidth <= 900;

  if (vpnStatus.connected && vpnStatus.server) {
    if (!connectedSince) connectedSince = Date.now();
    dot?.classList.add("online");
    badge?.classList.add("online");
    if (badge) {
      badge.textContent = isCompactViewport
        ? `ONLINE [${(vpnStatus.mode || "tun").toUpperCase()}]`
        : `ONLINE :: ${vpnStatus.server.name} [${(vpnStatus.mode || "tun").toUpperCase()}]`;
    }
    btnDisc?.classList.remove("hidden");
    hudBtnDisc?.classList.remove("hidden");
    trBadge?.classList.remove("hidden");

    if (hudNodeName) hudNodeName.textContent = `${vpnStatus.server.name} [${(vpnStatus.mode || "tun").toUpperCase()}]`;
    const p = vpnStatus.server.ping;
    const pingLabel = p > 0 ? `${p}ms` : (p === -1 ? "timeout" : "--");
    if (hudPing) {
      hudPing.textContent = pingLabel;
      hudPing.style.color = p > 0 && p < 100 ? "#22c55e" : p >= 100 ? "#eab308" : "#71717a";
    }

    mqbDot?.classList.add("online");
    if (mqbNodeTitle) mqbNodeTitle.textContent = vpnStatus.server.name;
    if (mqbNodeSub) {
      const loc = [vpnStatus.server.countryCode, vpnStatus.server.city || vpnStatus.server.country].filter(Boolean).join(" · ");
      mqbNodeSub.textContent = `${formatProtocolBadge(vpnStatus.server)} · ${loc || vpnStatus.server.server} · ${pingLabel}`;
    }
    if (mqbActionBtn) {
      mqbActionBtn.textContent = "■ Стоп";
      mqbActionBtn.classList.remove("btn-fast");
      mqbActionBtn.classList.add("btn-danger");
    }
  } else {
    connectedSince = null;
    dot?.classList.remove("online");
    badge?.classList.remove("online");
    if (badge) badge.textContent = "OFFLINE";
    btnDisc?.classList.add("hidden");
    hudBtnDisc?.classList.add("hidden");
    trBadge?.classList.add("hidden");

    if (hudNodeName) hudNodeName.textContent = "не подключен";
    if (hudPing) {
      hudPing.textContent = "--";
      hudPing.style.color = "#71717a";
    }
    if (hudDownSpeed) hudDownSpeed.textContent = "0.0 KB/s";
    if (hudUpSpeed) hudUpSpeed.textContent = "0.0 KB/s";

    mqbDot?.classList.remove("online");
    if (mqbNodeTitle) mqbNodeTitle.textContent = allServers.length > 0 ? `Узлов готово: ${allServers.length}` : "Нет узлов";
    if (mqbNodeSub) mqbNodeSub.textContent = allServers.length > 0 ? "Нажмите для списка или ⚡ Авто" : "Добавьте профиль или подписку";
    if (mqbActionBtn) {
      mqbActionBtn.textContent = allServers.length > 0 ? "⚡ Авто" : "+ Добавить";
      mqbActionBtn.classList.remove("btn-danger");
      mqbActionBtn.classList.add("btn-fast");
    }
  }
  updateRouteChainUI();
}

async function callBackendConnect(serverId) {
  if (window.go?.main?.App) {
    try {
      vpnStatus = await window.go.main.App.Connect(serverId);
    } catch (err) {
      appendLogLine(`[ERROR] Не удалось подключиться: ${err}`, true);
      bottomSheet.classList.remove("collapsed");
      switchDrawerTab("logs");
      showToast("[!] Ошибка запуска (открыт ЛОГ)", true);
    }
  }
  updateTopbarStatus();
  rebuildGlobeMarkers();
  renderServerTable();
}

async function callBackendDisconnect() {
  if (window.go?.main?.App) {
    vpnStatus = await window.go.main.App.Disconnect();
  }
  updateTopbarStatus();
  rebuildGlobeMarkers();
  renderServerTable();
}

document.getElementById("btnMainDisconnect")?.addEventListener("click", callBackendDisconnect);

btnPingAll?.addEventListener("click", async () => {
  if (window.go?.main?.App) {
    allServers = await window.go.main.App.PingAllServers();
    rebuildGlobeMarkers();
    renderServerTable();
    showToast("[✓] Пинг всех узлов обновлён");
  }
});

document.getElementById("btnOpenSubs")?.addEventListener("click", () => {
  setSubsImportError("");
  document.getElementById("subsModal")?.classList.remove("hidden");
  renderSubscriptionsList();
});

document.getElementById("btnOpenSettings")?.addEventListener("click", () => {
  document.getElementById("settingsModal")?.classList.remove("hidden");
  switchConfigTab("cfgCore");
});

// Переключение вкладок в модальном окне настроек
document.querySelectorAll("[data-cfg-tab]").forEach(btn => {
  btn.addEventListener("click", () => {
    const targetId = btn.getAttribute("data-cfg-tab");
    switchConfigTab(targetId);
  });
});

function switchConfigTab(targetId) {
  document.querySelectorAll("[data-cfg-tab]").forEach(b => {
    b.classList.toggle("active", b.getAttribute("data-cfg-tab") === targetId);
  });
  document.querySelectorAll(".cfg-pane").forEach(pane => {
    pane.classList.toggle("hidden", pane.id !== targetId);
  });
}

// Показ поля своего DNS при выборе custom
document.getElementById("setRemoteDns")?.addEventListener("change", e => {
  const customWrap = document.getElementById("customDnsWrap");
  if (customWrap) {
    customWrap.classList.toggle("hidden", e.target.value !== "custom");
  }
});

// Кнопка перерегистрации протокола sherme://
document.getElementById("btnRegisterProto")?.addEventListener("click", async () => {
  if (window.go?.main?.App) {
    try {
      const msg = await window.go.main.App.RegisterProtocols();
      showToast("[✓] " + (msg || "Протокол sherme:// зарегистрирован"));
    } catch (e) {
      showToast("[!] Ошибка регистрации протокола", true);
    }
  }
});

// Клик по бейджу MMDB в топбаре открывает вкладку настроек базы
document.getElementById("btnMmdbStatus")?.addEventListener("click", () => {
  document.getElementById("settingsModal")?.classList.remove("hidden");
  switchConfigTab("cfgSystem");
});

document.body.addEventListener("click", e => {
  const closeBtn = e.target.closest("[data-close]");
  if (closeBtn) {
    const targetId = closeBtn.getAttribute("data-close");
    document.getElementById(targetId)?.classList.add("hidden");
    return;
  }
  if (e.target.classList?.contains("overlay") && e.target.id) {
    e.target.classList.add("hidden");
  }
});

window.addEventListener("keydown", e => {
  if (e.key === "Escape") {
    document.querySelectorAll(".overlay:not(.hidden)").forEach(m => m.classList.add("hidden"));
  }
});

document.getElementById("btnAddRawLinks")?.addEventListener("click", async () => {
  const raw = document.getElementById("rawLinksInput")?.value.trim();
  if (!raw) {
    showToast("[!] Вставьте ключи, конфиг или ссылку", true);
    return;
  }
  await processImportText(raw);
});

document.getElementById("btnPasteRawLinks")?.addEventListener("click", async () => {
  try {
    let text = "";
    if (navigator.clipboard?.readText) {
      text = await navigator.clipboard.readText();
    }
    if (!text || !text.trim()) {
      showToast("[!] Буфер обмена пуст", true);
      return;
    }
    const rawInp = document.getElementById("rawLinksInput");
    if (rawInp) rawInp.value = text.trim();
    await processImportText(text.trim());
  } catch (err) {
    showToast("[!] Нажмите Ctrl+V для вставки из буфера", true);
  }
});

document.getElementById("btnAddSub")?.addEventListener("click", async () => {
  const name = document.getElementById("subNameInput")?.value.trim() || "Подписка";
  const url = document.getElementById("subUrlInput")?.value.trim();
  if (!url) {
    setSubsImportError("Введите ссылку на подписку (https://...)");
    showToast("[!] Введите ссылку на подписку", true);
    return;
  }
  await processImportText(url, name);
});

document.getElementById("btnPasteSubUrl")?.addEventListener("click", async () => {
  try {
    let text = "";
    if (navigator.clipboard?.readText) {
      text = await navigator.clipboard.readText();
    }
    if (!text || !text.trim()) {
      setSubsImportError("Буфер обмена пуст");
      showToast("[!] Буфер обмена пуст", true);
      return;
    }
    const urlInp = document.getElementById("subUrlInput");
    if (urlInp) urlInp.value = text.trim();
    const name = document.getElementById("subNameInput")?.value.trim() || "Подписка";
    await processImportText(text.trim(), name);
  } catch (err) {
    showToast("[!] Нажмите Ctrl+V для вставки из буфера", true);
  }
});

document.getElementById("btnUpdateSubs")?.addEventListener("click", async () => {
  if (window.go?.main?.App) {
    const res = await window.go.main.App.UpdateSubscriptions();
    allServers = res.servers;
    subscriptions = res.subscriptions;
    renderSubscriptionsList();
    rebuildGlobeMarkers();
    renderServerTable();
    showToast("[✓] Подписки обновлены");
  }
});

function renderSubscriptionsList() {
  const box = document.getElementById("subListContainer");
  if (!box) return;
  box.innerHTML = "";
  subscriptions.forEach(sub => {
    const div = document.createElement("div");
    div.className = "sub-item";
    div.innerHTML = `
      <div>
        <strong>${escapeHtml(sub.name)}</strong>
        <span class="muted" style="margin-left:8px;">${escapeHtml(sub.updatedAt)}</span>
      </div>
      <button class="btn btn-sm btn-danger" data-del-sub="${sub.id}">удалить</button>
    `;
    box.appendChild(div);
  });
}

document.getElementById("subListContainer")?.addEventListener("click", async e => {
  const btn = e.target.closest("button[data-del-sub]");
  if (!btn) return;
  const subId = btn.getAttribute("data-del-sub");
  if (window.go?.main?.App) {
    const res = await window.go.main.App.DeleteSubscription(subId);
    allServers = res.servers;
    subscriptions = res.subscriptions;
    renderSubscriptionsList();
    rebuildGlobeMarkers();
    renderServerTable();
  }
});

// Скачивание локальной геобазы MaxMind (.mmdb)
const btnDownloadMmdbEl = document.getElementById("btnDownloadMmdb") || document.getElementById("btnDownloadMMDB");
btnDownloadMmdbEl?.addEventListener("click", async () => {
  showToast("[...] Скачивание GeoLite2-City.mmdb (~60 МБ)...");
  try {
    await window.go.main.App.DownloadGeoDB();
    const data = await window.go.main.App.GetInitialData();
    allServers = data.servers || [];
    vpnStatus = data.status || vpnStatus;
    updateTopbarStatus();
    rebuildGlobeMarkers();
    renderServerTable();
    showToast("[✓] База MaxMind установлена, координаты пересчитаны!");
  } catch (err) {
    showToast("[!] Ошибка загрузки MMDB (см. ЛОГ)", true);
  }
});

// Экспорт и импорт резервной копии
document.getElementById("btnExportBackup")?.addEventListener("click", async () => {
  if (!window.go?.main?.App) return;
  const jsonStr = await window.go.main.App.ExportBackup();
  const backupInp = document.getElementById("backupJsonInput");
  if (backupInp) backupInp.value = jsonStr;
  if (navigator.clipboard?.writeText) {
    try { await navigator.clipboard.writeText(jsonStr); } catch (_) {}
  }
  showToast("[✓] Полный JSON-бэкап скопирован в буфер обмена");
});

document.getElementById("btnImportBackup")?.addEventListener("click", async () => {
  if (!window.go?.main?.App) return;
  const backupInp = document.getElementById("backupJsonInput");
  let text = (backupInp?.value || "").trim();
  if (!text && navigator.clipboard?.readText) {
    try { text = (await navigator.clipboard.readText() || "").trim(); } catch (_) {}
  }
  if (!text || !text.startsWith("{")) {
    setSubsImportError("Вставьте JSON резервной копии в поле ниже или скопируйте в буфер");
    showToast("[!] Вставьте JSON-бэкап в поле или буфер", true);
    return;
  }
  try {
    const data = await window.go.main.App.ImportBackup(text);
    allServers = data.servers || [];
    subscriptions = data.subscriptions || [];
    favorites = data.favorites || {};
    if (data.settings) {
      appSettings = data.settings;
      syncSettingsToForm();
    }
    if (backupInp) backupInp.value = "";
    setSubsImportError("");
    document.getElementById("subsModal")?.classList.add("hidden");
    await loadAndRenderPresets();
    renderSubscriptionsList();
    rebuildGlobeMarkers();
    renderServerTable();
    showToast("[✓] Бэкап успешно восстановлен");
  } catch (err) {
    setSubsImportError("Ошибка импорта бэкапа: " + (err?.message || err));
    showToast("[!] Ошибка импорта бэкапа", true);
  }
});

// Сохранение всех настроек и правил маршрутизации
document.getElementById("btnSaveSettings")?.addEventListener("click", async () => {
  const updated = {
    mode: document.getElementById("setMode")?.value || "tun",
    tunStack: document.getElementById("setTunStack")?.value || "system",
    routeMode: document.getElementById("setRouteMode")?.value || "all",
    remoteDns: document.getElementById("setRemoteDns")?.value || "1.1.1.1",
    customDns: document.getElementById("setCustomDns")?.value.trim() || "",
    mixedPort: appSettings.mixedPort || 2080,
    killSwitch: !!document.getElementById("setKillSwitch")?.checked,
    dnsLeakProtection: !!document.getElementById("setDnsLeak")?.checked,
    tlsFragment: !!document.getElementById("setTlsFragment")?.checked,
    webRtcProtection: !!document.getElementById("setWebRtcProtection")?.checked,
    allowLan: !!document.getElementById("setAllowLAN")?.checked,
    failoverEnabled: !!document.getElementById("setFailover")?.checked,
    autoUpdateSubs: !!document.getElementById("setAutoUpdateSubs")?.checked,
    autoCheckUpdates: !!document.getElementById("setAutoCheckUpdates")?.checked,
    minimizeToTray: !!document.getElementById("setMinimizeToTray")?.checked,
    autoStartWindows: !!document.getElementById("setAutoStart")?.checked,
    autoConnect: !!document.getElementById("setAutoConnect")?.checked,
    autoConnectId: appSettings.autoConnectId || "auto_best",
    activePreset: currentPresetId || appSettings.activePreset || "",
    proxyProcesses: document.getElementById("setProxyProcesses")?.value.trim() || "",
    directProcesses: document.getElementById("setDirectProcesses")?.value.trim() || "",
    proxyDomains: document.getElementById("setProxyDomains")?.value.trim() || "",
    directDomains: document.getElementById("setDirectDomains")?.value.trim() || "",
    blockDomains: document.getElementById("setBlockDomains")?.value.trim() || ""
  };
  if (window.go?.main?.App) {
    appSettings = await window.go.main.App.SaveSettings(updated);
  }
  document.getElementById("settingsModal")?.classList.add("hidden");
  showToast("[✓] Конфигурация и маршрутизация сохранены");
});

function syncSettingsToForm() {
  if (document.getElementById("setMode")) document.getElementById("setMode").value = appSettings.mode || "tun";
  if (document.getElementById("setTunStack")) document.getElementById("setTunStack").value = appSettings.tunStack || "system";
  if (document.getElementById("setRouteMode")) document.getElementById("setRouteMode").value = appSettings.routeMode || "all";
  if (document.getElementById("setRemoteDns")) {
    document.getElementById("setRemoteDns").value = appSettings.remoteDns || "1.1.1.1";
    const customWrap = document.getElementById("customDnsWrap");
    if (customWrap) {
      customWrap.classList.toggle("hidden", appSettings.remoteDns !== "custom");
    }
  }
  if (document.getElementById("setCustomDns")) document.getElementById("setCustomDns").value = appSettings.customDns || "";
  if (document.getElementById("setKillSwitch")) document.getElementById("setKillSwitch").checked = appSettings.killSwitch !== false;
  if (document.getElementById("setDnsLeak")) document.getElementById("setDnsLeak").checked = appSettings.dnsLeakProtection !== false;
  if (document.getElementById("setTlsFragment")) document.getElementById("setTlsFragment").checked = !!appSettings.tlsFragment;
  if (document.getElementById("setWebRtcProtection")) document.getElementById("setWebRtcProtection").checked = appSettings.webRtcProtection !== false;
  if (document.getElementById("setAllowLAN")) {
    document.getElementById("setAllowLAN").checked = !!appSettings.allowLan;
    updateLanShareUI(!!appSettings.allowLan);
  }
  if (document.getElementById("setFailover")) document.getElementById("setFailover").checked = appSettings.failoverEnabled !== false;
  if (document.getElementById("setAutoUpdateSubs")) document.getElementById("setAutoUpdateSubs").checked = appSettings.autoUpdateSubs !== false;
  if (document.getElementById("setAutoCheckUpdates")) document.getElementById("setAutoCheckUpdates").checked = appSettings.autoCheckUpdates !== false;
  if (document.getElementById("setMinimizeToTray")) document.getElementById("setMinimizeToTray").checked = appSettings.minimizeToTray !== false;
  if (document.getElementById("setAutoStart")) document.getElementById("setAutoStart").checked = !!appSettings.autoStartWindows;
  if (document.getElementById("setAutoConnect")) document.getElementById("setAutoConnect").checked = !!appSettings.autoConnect;
  if (document.getElementById("setProxyProcesses")) document.getElementById("setProxyProcesses").value = appSettings.proxyProcesses || "";
  if (document.getElementById("setDirectProcesses")) document.getElementById("setDirectProcesses").value = appSettings.directProcesses || "";
  if (document.getElementById("setProxyDomains")) document.getElementById("setProxyDomains").value = appSettings.proxyDomains || "";
  if (document.getElementById("setDirectDomains")) document.getElementById("setDirectDomains").value = appSettings.directDomains || "";
  if (document.getElementById("setBlockDomains")) document.getElementById("setBlockDomains").value = appSettings.blockDomains || "";
  if (appSettings.activePreset) currentPresetId = appSettings.activePreset;
}

// --- Управление пресетами маршрутизации ---
let allPresets = [];
let currentPresetId = "";

async function loadAndRenderPresets() {
  const container = document.getElementById("presetChipsContainer");
  if (!container || !window.go?.main?.App?.GetPresets) return;

  try {
    allPresets = await window.go.main.App.GetPresets() || [];
  } catch (e) {
    return;
  }

  container.innerHTML = "";
  allPresets.forEach(p => {
    const chip = document.createElement("button");
    chip.className = "preset-chip" + (currentPresetId === p.id ? " active" : "");
    chip.setAttribute("data-preset-id", p.id);
    chip.title = p.description || p.name;
    chip.innerHTML = `
      <span>${escapeHtml(p.name)}</span>
      ${!p.isDefault ? `<span class="btn-del-preset" data-del-preset="${p.id}" title="Удалить пресет">×</span>` : ""}
    `;
    container.appendChild(chip);
  });
}

document.getElementById("presetChipsContainer")?.addEventListener("click", async (e) => {
  const delBtn = e.target.closest("[data-del-preset]");
  if (delBtn) {
    e.stopPropagation();
    const pid = delBtn.getAttribute("data-del-preset");
    if (window.go?.main?.App) {
      allPresets = await window.go.main.App.DeletePreset(pid);
      if (currentPresetId === pid) currentPresetId = "";
      await loadAndRenderPresets();
      showToast("[✓] Пользовательский пресет удален");
    }
    return;
  }

  const chip = e.target.closest("[data-preset-id]");
  if (!chip) return;
  const pid = chip.getAttribute("data-preset-id");
  if (window.go?.main?.App) {
    currentPresetId = pid;
    appSettings = await window.go.main.App.ApplyPreset(pid);
    syncSettingsToForm();
    await loadAndRenderPresets();
    const preset = allPresets.find(p => p.id === pid);
    showToast(`[✓] Применён пресет: ${preset?.name || pid}`);
  }
});

document.getElementById("btnOpenSavePreset")?.addEventListener("click", () => {
  document.getElementById("savePresetModal")?.classList.remove("hidden");
  const nameInp = document.getElementById("presetNameInput");
  if (nameInp) nameInp.value = "";
  const descInp = document.getElementById("presetDescInput");
  if (descInp) descInp.value = "";
});

document.getElementById("btnConfirmSavePreset")?.addEventListener("click", async () => {
  const name = document.getElementById("presetNameInput")?.value.trim();
  const desc = document.getElementById("presetDescInput")?.value.trim();
  if (!name) {
    showToast("[!] Введите название пресета", true);
    return;
  }
  const newPreset = {
    id: "custom_" + Date.now(),
    name: name,
    description: desc || "Пользовательский пресет",
    isDefault: false,
    routeMode: document.getElementById("setRouteMode")?.value || "all",
    proxyProcesses: document.getElementById("setProxyProcesses")?.value.trim() || "",
    directProcesses: document.getElementById("setDirectProcesses")?.value.trim() || "",
    proxyDomains: document.getElementById("setProxyDomains")?.value.trim() || "",
    directDomains: document.getElementById("setDirectDomains")?.value.trim() || "",
    blockDomains: document.getElementById("setBlockDomains")?.value.trim() || ""
  };

  if (window.go?.main?.App) {
    allPresets = await window.go.main.App.SavePreset(newPreset);
    currentPresetId = newPreset.id;
    document.getElementById("savePresetModal")?.classList.add("hidden");
    await loadAndRenderPresets();
    showToast(`[✓] Пресет сохранён: ${name}`);
  }
});

// --- Тест CDN + Smart Failover (UI) ---
async function runCdnBenchmark(serverId) {
  if (!window.go?.main?.App?.BenchmarkVsmCDNs) return;
  showToast("[...] Тест CDN: замер серверов...");
  try {
    const results = await window.go.main.App.BenchmarkVsmCDNs(serverId);
    const live = (results || []).filter(r => r.ok);
    if (live.length > 0) {
      const fastest = live[0];
      try {
        await window.go.main.App.ApplyFastestCDN(serverId);
        showToast(`[✓] Быстрый CDN: ${fastest.url} (${fastest.rttMs} мс) — применён`);
      } catch (e) {
        showToast(`[i] Быстрый CDN: ${fastest.url} (${fastest.rttMs} мс)`, false);
      }
    } else {
      showToast("[!] Ни один CDN не отвечает", true);
    }
    (results || []).forEach(r => {
      appendLogLine(`[CDN] ${r.url} — ${r.ok ? r.rttMs + " мс (HTTP " + r.status + ")" : "недоступен" + (r.status ? " (HTTP " + r.status + ")" : "")}`);
    });
  } catch (err) {
    showToast("[!] Ошибка теста CDN (см. ЛОГ)", true);
    appendLogLine(`[ERROR] Тест CDN: ${err}`, true);
  }
}

async function updateFailoverStatusUI() {
  const el = document.getElementById("failoverStatus");
  if (!el || !window.go?.main?.App?.GetFailoverStatus) return;
  try {
    const st = await window.go.main.App.GetFailoverStatus();
    if (!st) return;
    if (st.lastFailover) {
      el.textContent = `failover: ${st.lastSwitchAt || ""} → ${st.lastFailover}`;
      el.classList.remove("hidden");
    } else if (st.enabled) {
      el.textContent = "failover: активен (мониторинг)";
      el.classList.remove("hidden");
    } else {
      el.classList.add("hidden");
    }
  } catch (e) {}
}

// --- Диагностика 1 кликом (UI) ---
document.getElementById("btnRunDiagnostics")?.addEventListener("click", async () => {
  if (!window.go?.main?.App?.RunDiagnostics) return;
  const out = document.getElementById("diagnosticsOutput");
  const copyBtn = document.getElementById("btnCopyDiagnostics");
  showToast("[...] Сбор diagnostics...");
  try {
    const res = await window.go.main.App.RunDiagnostics();
    if (out) {
      out.textContent = res.text || "";
      out.classList.remove("hidden");
    }
    copyBtn?.classList.remove("hidden");
    showToast("[✓] Диагностика готова");
  } catch (err) {
    showToast("[!] Ошибка диагностики", true);
  }
});

document.getElementById("btnCopyDiagnostics")?.addEventListener("click", async () => {
  const text = document.getElementById("diagnosticsOutput")?.textContent || "";
  if (!text) return;
  await navigator.clipboard.writeText(text);
  showToast("[✓] Отчёт диагностики скопирован");
});

// --- Kill Switch / Always-On: переход в системные настройки VPN ---
document.getElementById("btnOpenVpnSettings")?.addEventListener("click", async () => {
  if (window.go?.main?.App?.OpenVpnSettings) {
    try {
      await window.go.main.App.OpenVpnSettings();
    } catch (e) {
      showToast("[!] Не удалось открыть настройки VPN", true);
    }
  }
});

// --- Смена иконки приложения (маскировка) ---
document.querySelectorAll("[data-app-icon]")?.forEach(btn => {
  btn.addEventListener("click", async () => {
    const mode = btn.getAttribute("data-app-icon");
    if (window.ShermeNative?.setAppIcon) {
      window.ShermeNative.setAppIcon(mode);
      showToast(`[✓] Иконка изменена (применится через несколько секунд)`);
    } else {
      showToast("[!] Смена иконки доступна только в Android-приложении", true);
    }
  });
});

// --- Раздача прокси в локальную сеть (Allow LAN) ---
async function updateLanShareUI(enabled) {
  const infoEl = document.getElementById("lanShareInfo");
  const textEl = document.getElementById("lanShareAddressText");
  const warnEl = document.getElementById("lanShareWarning");
  if (!infoEl) return;
  if (enabled) {
    infoEl.classList.remove("hidden");
    if (window.go?.main?.App?.GetLanShareInfo) {
      try {
        const info = await window.go.main.App.GetLanShareInfo();
        if (info && textEl) {
          textEl.textContent = info.addresses && info.addresses.length > 0
            ? info.addresses[0]
            : `Wi-Fi не подключен (порт ${info.port})`;
        }
        if (warnEl && info?.warning) {
          warnEl.textContent = "⚠ " + info.warning;
          warnEl.classList.remove("hidden");
        }
      } catch (e) {
        // Fallback на старый API GetLANAddresses
        if (window.go?.main?.App?.GetLANAddresses) {
          try {
            const ips = await window.go.main.App.GetLANAddresses();
            if (ips && ips.length > 0 && textEl) {
              textEl.textContent = `http://${ips[0]}`;
            }
          } catch (e2) {}
        }
      }
    } else if (window.go?.main?.App?.GetLANAddresses) {
      try {
        const ips = await window.go.main.App.GetLANAddresses();
        if (ips && ips.length > 0 && textEl) {
          textEl.textContent = `http://${ips[0]}`;
        }
      } catch (e) {}
    }
  } else {
    infoEl.classList.add("hidden");
  }
}

document.getElementById("setAllowLAN")?.addEventListener("change", (e) => {
  updateLanShareUI(e.target.checked);
});

document.getElementById("btnCopyLanAddress")?.addEventListener("click", async () => {
  const text = document.getElementById("lanShareAddressText")?.textContent || "";
  if (text && text !== "--") {
    await navigator.clipboard.writeText(text);
    showToast(`[✓] LAN Proxy адрес скопирован: ${text}`);
  }
});

// --- Плавающий виджет HUD (спидометр и управление) ---
const floatingHud = document.getElementById("floatingHud");
const btnHudToggle = document.getElementById("btnHudToggle");
const btnHudClose = document.getElementById("btnHudClose");

btnHudToggle?.addEventListener("click", () => {
  floatingHud?.classList.toggle("hidden");
  const isShown = !floatingHud?.classList.contains("hidden");
  btnHudToggle.classList.toggle("btn-accent", isShown);
});

btnHudClose?.addEventListener("click", () => {
  floatingHud?.classList.add("hidden");
  btnHudToggle?.classList.remove("btn-accent");
});

document.getElementById("hudBtnQuickBest")?.addEventListener("click", () => {
  document.getElementById("btnQuickBest")?.click();
});

document.getElementById("hudBtnDisconnect")?.addEventListener("click", () => {
  callBackendDisconnect();
});

function escapeHtml(str) {
  return String(str || "").replace(/[&<>"']/g, m => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[m]));
}

// --- 6. Старт приложения и подписка на события Wails ---
async function initApp() {
  if (window.runtime?.EventsOn) {
    window.runtime.EventsOn("vpn:status", st => {
      vpnStatus = st;
      updateTopbarStatus();
      rebuildGlobeMarkers();
      renderServerTable();
    });

    window.runtime.EventsOn("vpn:log", line => {
      appendLogLine(line, false);
    });

    window.runtime.EventsOn("vpn:error", errMsg => {
      showToast("[!] " + errMsg, true);
      const subsModalOpen = !document.getElementById("subsModal")?.classList.contains("hidden");
      if (subsModalOpen) {
        setSubsImportError(errMsg);
      } else {
        bottomSheet.classList.remove("collapsed");
        switchDrawerTab("logs");
      }
    });

    window.runtime.EventsOn("vpn:nodes_updated", nodes => {
      if (Array.isArray(nodes)) {
        allServers = nodes;
        rebuildGlobeMarkers();
        renderServerTable();
      }
    });

    window.runtime.EventsOn("vpn:traffic", sample => {
      const trBadge = document.getElementById("trafficBadge");
      if (trBadge && vpnStatus.connected) {
        trBadge.textContent = `↓ ${formatBytesSpeed(sample.down)}  ↑ ${formatBytesSpeed(sample.up)}`;
      }
      const hudDownSpeed = document.getElementById("hudDownSpeed");
      const hudUpSpeed = document.getElementById("hudUpSpeed");
      if (hudDownSpeed && vpnStatus.connected) hudDownSpeed.textContent = formatBytesSpeed(sample.down);
      if (hudUpSpeed && vpnStatus.connected) hudUpSpeed.textContent = formatBytesSpeed(sample.up);
    });

    window.runtime.EventsOn("vpn:deeplink", payload => {
      if (payload?.servers) allServers = payload.servers;
      if (payload?.subscriptions) subscriptions = payload.subscriptions;
      rebuildGlobeMarkers();
      renderServerTable();
      bottomSheet.classList.remove("collapsed");
      switchDrawerTab("nodes");
      showToast("[+] Импортировано по ссылке из браузера!");
    });

    window.runtime.EventsOn("vpn:failover", st => {
      if (!st) return;
      if (st.lastFailover) {
        appendLogLine(`[FAILOVER] Переключение на ${st.lastFailover} (${st.lastReason || "сбой узла"})`);
      }
      updateFailoverStatusUI();
    });

    window.runtime.EventsOn("vpn:update_available", result => {
      showUpdateModal(result);
    });

    window.runtime.EventsOn("vpn:update_progress", prog => {
      const wrap = document.getElementById("updateProgressWrap");
      const bar = document.getElementById("updateProgressBar");
      const status = document.getElementById("updateProgressStatus");
      const percent = document.getElementById("updateProgressPercent");

      if (wrap) wrap.classList.remove("hidden");
      if (bar) bar.style.width = `${Math.min(100, Math.max(0, prog.percent))}%`;
      if (percent) percent.textContent = `${Math.round(prog.percent)}%`;
      if (status) {
        status.textContent = prog.message;
        status.style.color = prog.status === "error" ? "#ef4444" : prog.status === "completed" ? "#22c55e" : "#38bdf8";
      }

      if (prog.status === "completed") {
        showToast(`[✓] ${prog.message}`);
        refreshCoreVersionsUI();
        setTimeout(() => {
          document.getElementById("updateModal")?.classList.add("hidden");
        }, 3000);
      }
    });
  }

  if (window.go?.main?.App) {
    const data = await window.go.main.App.GetInitialData();
    allServers = data.servers || [];
    subscriptions = data.subscriptions || [];
    favorites = data.favorites || {};
    appSettings = data.settings || appSettings;
    vpnStatus = data.status || vpnStatus;
    syncSettingsToForm();
    await loadAndRenderPresets();
  }

  appendLogLine("[INIT] Sherme готов. Поддерживаются Ctrl+V и ссылки sherme://.");
  updateTopbarStatus();
  rebuildGlobeMarkers();
  renderServerTable();
  updateFailoverStatusUI();
  await refreshCoreVersionsUI();
}

// --- Управление всплывающим окном обновления ядер ---
let latestUpdateResult = null;

async function refreshCoreVersionsUI() {
  if (!window.go?.main?.App?.GetCoreVersions) return;
  try {
    const vers = await window.go.main.App.GetCoreVersions();
    const lblSb = document.getElementById("lblSingBoxVer");
    const lblXr = document.getElementById("lblXrayVer");
    if (lblSb && vers.singBox) lblSb.textContent = vers.singBox;
    if (lblXr && vers.xray) lblXr.textContent = vers.xray;
  } catch (e) {}
}

function showUpdateModal(result) {
  latestUpdateResult = result;
  const listEl = document.getElementById("updateCoresList");
  if (!listEl) return;
  listEl.innerHTML = "";

  (result.cores || []).forEach(core => {
    const item = document.createElement("div");
    item.className = "update-core-item";
    const hasUp = core.hasUpdate;
    item.innerHTML = `
      <div class="update-core-header">
        <span class="update-core-title">${escapeHtml(core.displayName || core.name)}</span>
        ${hasUp ? `<span class="update-badge">NEW: v${escapeHtml(core.latestVersion)}</span>` : `<span class="muted" style="font-size:10px;">актуально</span>`}
      </div>
      <div class="update-ver-compare">
        Текущая: <span style="color:#e4e4e7;">${escapeHtml(core.currentVersion)}</span> → Доступная: <span style="color:#22c55e; font-weight:600;">v${escapeHtml(core.latestVersion)}</span>
      </div>
      ${core.releaseNotes ? `<div class="update-notes-preview">${escapeHtml(core.releaseNotes)}</div>` : ""}
      <div class="row-end" style="margin-top: 6px;">
        <button class="btn btn-sm ${hasUp ? "btn-accent" : ""}" data-update-core="${core.name}">
          ${hasUp ? "Обновить" : "Переустановить"}
        </button>
      </div>
    `;
    listEl.appendChild(item);
  });

  document.getElementById("updateProgressWrap")?.classList.add("hidden");
  document.getElementById("updateModal")?.classList.remove("hidden");
}

document.getElementById("updateCoresList")?.addEventListener("click", async (e) => {
  const btn = e.target.closest("[data-update-core]");
  if (!btn) return;
  const core = btn.getAttribute("data-update-core");
  startCoreUpdate(core);
});

document.getElementById("btnApplyAllUpdates")?.addEventListener("click", () => {
  startCoreUpdate("all");
});

document.getElementById("btnCheckCoreUpdatesManual")?.addEventListener("click", async () => {
  showToast("[...] Проверка обновлений ядер на GitHub...");
  if (window.go?.main?.App?.CheckForCoreUpdates) {
    try {
      const res = await window.go.main.App.CheckForCoreUpdates(false);
      showUpdateModal(res);
      if (!res.hasAnyUpdate) {
        showToast("[✓] Все ядра имеют актуальные версии!");
      }
    } catch (err) {
      showToast("[!] Ошибка связи с GitHub", true);
    }
  }
});

document.getElementById("btnUpdateSingBoxSingle")?.addEventListener("click", () => {
  startCoreUpdate("sing-box", true);
});

document.getElementById("btnUpdateXraySingle")?.addEventListener("click", () => {
  startCoreUpdate("xray", true);
});

async function startCoreUpdate(coreName, openModal = false) {
  if (openModal) {
    if (latestUpdateResult) {
      showUpdateModal(latestUpdateResult);
    } else {
      const listEl = document.getElementById("updateCoresList");
      if (listEl) {
        listEl.innerHTML = `<div class="update-core-item"><div class="update-core-title">Обновление компонента: ${escapeHtml(coreName)}</div></div>`;
      }
      document.getElementById("updateModal")?.classList.remove("hidden");
    }
  }
  const wrap = document.getElementById("updateProgressWrap");
  const bar = document.getElementById("updateProgressBar");
  const status = document.getElementById("updateProgressStatus");
  const percent = document.getElementById("updateProgressPercent");

  if (wrap) wrap.classList.remove("hidden");
  if (bar) bar.style.width = "5%";
  if (status) {
    status.textContent = `Подготовка обновления ${coreName}...`;
    status.style.color = "#38bdf8";
  }
  if (percent) percent.textContent = "5%";

  if (window.go?.main?.App?.UpdateCore) {
    try {
      let dlUrl = "";
      if (latestUpdateResult && Array.isArray(latestUpdateResult.cores)) {
        const matched = latestUpdateResult.cores.find(c => c.name === coreName && c.downloadUrl)
          || latestUpdateResult.cores.find(c => c.name === "sherme-android" && c.downloadUrl);
        if (matched && matched.downloadUrl) dlUrl = matched.downloadUrl;
      }
      await window.go.main.App.UpdateCore(coreName, dlUrl);
    } catch (err) {
      if (status) {
        status.textContent = "Ошибка: " + err;
        status.style.color = "#ef4444";
      }
      showToast("[!] Ошибка обновления ядра", true);
    }
  }
}

// --- Мобильный док, быстрая карточка одной рукой и свайп шторки ---
(function initMobileUX() {
  const sheet = document.getElementById("bottomSheet");
  const bar = document.getElementById("sheetToggle");

  function syncDrawerBodyClass() {
    if (!sheet) return;
    document.body.classList.toggle("drawer-open", !sheet.classList.contains("collapsed"));
  }
  syncDrawerBodyClass();
  if (sheet && typeof MutationObserver !== "undefined") {
    new MutationObserver(syncDrawerBodyClass).observe(sheet, { attributes: true, attributeFilter: ["class"] });
  }

  document.getElementById("btnCollapseDrawer")?.addEventListener("click", (e) => {
    e.stopPropagation();
    sheet?.classList.add("collapsed");
  });

  document.getElementById("btnDockSubs")?.addEventListener("click", (e) => {
    e.stopPropagation();
    document.getElementById("btnOpenSubs")?.click();
  });

  document.getElementById("btnDockSettings")?.addEventListener("click", (e) => {
    e.stopPropagation();
    document.getElementById("btnOpenSettings")?.click();
  });

  document.getElementById("mqbOpenNodes")?.addEventListener("click", () => {
    sheet?.classList.remove("collapsed");
    switchDrawerTab("nodes");
  });

  document.getElementById("mqbActionBtn")?.addEventListener("click", () => {
    if (vpnStatus.connected) {
      callBackendDisconnect();
    } else if (allServers.length > 0) {
      document.getElementById("btnQuickBest")?.click();
    } else {
      document.getElementById("btnOpenSubs")?.click();
    }
  });

  // Свайп вверх/вниз по заголовку шторки
  if (bar && sheet) {
    let startY = 0;
    bar.addEventListener("touchstart", (e) => {
      if (e.touches.length === 1) startY = e.touches[0].clientY;
    }, { passive: true });
    bar.addEventListener("touchend", (e) => {
      if (!startY || e.changedTouches.length !== 1) return;
      const dy = e.changedTouches[0].clientY - startY;
      startY = 0;
      if (dy < -36) {
        sheet.classList.remove("collapsed");
      } else if (dy > 36) {
        sheet.classList.add("collapsed");
      }
    }, { passive: true });
  }
})();

window.addEventListener("DOMContentLoaded", initApp);