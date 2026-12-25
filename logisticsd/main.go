package main

import (
    "database/sql"
    "embed"
    "encoding/json"
    "errors"
    "fmt"
    "html/template"
    "log"
    "math"
    "net/http"
    "os"
    "sort"
    "strings"
    "time"

    _ "github.com/lib/pq"
)

//go:embed templates/*.html
var templateFS embed.FS

var printTmpl = template.Must(template.ParseFS(templateFS, "templates/print.html"))

// VehicleSpec holds cargo dimensions and limits from external fleet_specs.json.
type VehicleSpec struct {
    LicensePlate string  `json:"license_plate"`
    Name         string  `json:"name"`
    Category     string  `json:"category"`
    Driver       string  `json:"driver"`
    MaxWeightKg  float64 `json:"max_weight_kg"`
    MaxVolumeM3  float64 `json:"max_volume_m3"`
    LengthCm     int     `json:"length_cm"`
    WidthCm      int     `json:"width_cm"`
    HeightCm     int     `json:"height_cm"`
}

// Depot represents the starting warehouse location loaded from fleet_specs.json.
type Depot struct {
    Name    string  `json:"name"`
    Address string  `json:"address"`
    Lat     float64 `json:"lat"`
    Lng     float64 `json:"lng"`
}

// FleetConfig represents the integrator-managed fleet_specs.json file.
type FleetConfig struct {
    Depot    *Depot        `json:"depot,omitempty"`
    Vehicles []VehicleSpec `json:"vehicles"`
}

// Picking represents a delivery order row read from Odoo PostgreSQL.
type Picking struct {
    ID       int     `json:"id"`
    Name     string  `json:"name"`
    Partner  string  `json:"partner"`
    State    string  `json:"state"`
    Lat      float64 `json:"lat"`
    Lng      float64 `json:"lng"`
    WeightKg float64 `json:"weight_kg"`
    VolumeM3 float64 `json:"volume_m3"`
}

// RouteStop represents a single stop in the route plan with LIFO load order.
type RouteStop struct {
    Sequence  int     `json:"sequence"`
    LoadOrder int     `json:"load_order"`
    PickingID int     `json:"picking_id"`
    Name      string  `json:"name"`
    Partner   string  `json:"partner"`
    State     string  `json:"state"`
    Lat       float64 `json:"lat"`
    Lng       float64 `json:"lng"`
    WeightKg  float64 `json:"weight_kg"`
    VolumeM3  float64 `json:"volume_m3"`
    DistKm    float64 `json:"dist_km"`
    LoadSlot  string  `json:"load_slot"`
}

// VehicleRoute represents a compiled route for a single vehicle in the multi-vehicle plan.
type VehicleRoute struct {
    VehicleSpec   VehicleSpec `json:"vehicle_spec"`
    SelectedTruck string      `json:"selected_truck"`
    RouteMode     string      `json:"route_mode"`
    TotalWeightKg float64     `json:"total_weight_kg"`
    TotalVolumeM3 float64     `json:"total_volume_m3"`
    TotalDistKm   float64     `json:"total_dist_km"`
    Stops         []RouteStop `json:"stops"`
    RouteGeometry [][]float64 `json:"route_geometry"`
}

// PlanResponse is returned by /api/v1/plan.
// Top-level vehicle/route fields reflect the selected vehicle for UI and /print compatibility.
type PlanResponse struct {
    Engine        string         `json:"engine"`
    Service       string         `json:"service"`
    RouteMode     string         `json:"route_mode"`
    GeneratedAt   string         `json:"generated_at"`
    Vehicles      []VehicleSpec  `json:"vehicles"`
    Routes        []VehicleRoute `json:"routes"`
    Unassigned    []Picking      `json:"unassigned"`
    SelectedTruck string         `json:"selected_truck"`
    VehicleSpec   VehicleSpec    `json:"vehicle_spec"`
    TotalWeightKg float64        `json:"total_weight_kg"`
    TotalVolumeM3 float64        `json:"total_volume_m3"`
    TotalDistKm   float64        `json:"total_dist_km"`
    Depot         Depot          `json:"depot"`
    Stops         []RouteStop    `json:"stops"`
    RouteGeometry [][]float64    `json:"route_geometry"`
    Note          string         `json:"note"`
}

// printPageData is the view model passed to templates/print.html.
type printPageData struct {
    Plan        PlanResponse
    SortedStops []RouteStop
    WeightPct   float64
    VolPct      float64
    WeightClass string
    VolClass    string
    CargoSVG    template.HTML
}

// osrmRouteResponse mirrors the minimal fields we read from OSRM /route/v1/driving.
type osrmRouteResponse struct {
    Code   string `json:"code"`
    Routes []struct {
	Distance float64 `json:"distance"`
	Geometry struct {
	    Coordinates [][]float64 `json:"coordinates"`
	} `json:"geometry"`
    } `json:"routes"`
}

var (
    db         *sql.DB
    osrmClient = &http.Client{Timeout: 8 * time.Second}
    fleetSpecs FleetConfig
    // Temporary cargo weights/volumes keyed by picking ID until Odoo product weights are wired.
    cargoEstimates = map[int]struct {
	Weight float64
	Volume float64
    }{
	1:  {Weight: 120, Volume: 0.30},
	25: {Weight: 95, Volume: 0.28},
	26: {Weight: 60, Volume: 0.18},
	27: {Weight: 85, Volume: 0.24},
	28: {Weight: 55, Volume: 0.16},
    }
)

// loadFleetSpecs loads depot and vehicle definitions from fleet_specs.json without silent defaults.
func loadFleetSpecs(path string) error {
    data, err := os.ReadFile(path)
    if err != nil {
	return fmt.Errorf("failed to read fleet specs file %s: %w", path, err)
    }
    var cfg FleetConfig
    if err := json.Unmarshal(data, &cfg); err != nil {
	return fmt.Errorf("failed to parse fleet specs file %s: %w", path, err)
    }
    if len(cfg.Vehicles) == 0 {
	return fmt.Errorf("fleet specs file %s contains no vehicles", path)
    }
    if cfg.Depot == nil || (cfg.Depot.Lat == 0 && cfg.Depot.Lng == 0) {
	return fmt.Errorf("fleet specs file %s is missing valid depot coordinates", path)
    }
    fleetSpecs = cfg
    log.Printf("loaded %d vehicle specs and depot %q (%.4f, %.4f) from %s",
	len(cfg.Vehicles), cfg.Depot.Name, cfg.Depot.Lat, cfg.Depot.Lng, path)
    return nil
}

func currentDepot() Depot {
    return *fleetSpecs.Depot
}

func initDB() {
    host := envOr("PG_HOST", "db")
    port := envOr("PG_PORT", "5432")
    user := envOr("PG_USER", "odoo")
    pass := envOr("PG_PASSWORD", "myodoo_secret")
    name := envOr("PG_DB", "odoo")
    ssl := envOr("PG_SSLMODE", "disable")

    dsn := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
	host, port, user, pass, name, ssl)

    var err error
    db, err = sql.Open("postgres", dsn)
    if err != nil {
	log.Printf("db open error: %v", err)
	db = nil
	return
    }
    if err := db.Ping(); err != nil {
	log.Printf("db ping failed (%s/%s): %v", host, name, err)
	return
    }
    log.Printf("connected to Odoo PostgreSQL (%s:%s/%s)", host, port, name)
}

func envOr(key, fallback string) string {
    v := strings.TrimSpace(os.Getenv(key))
    if v == "" {
	return fallback
    }
    return v
}

func haversineKm(lat1, lon1, lat2, lon2 float64) float64 {
    const r = 6371.0
    dLat := (lat2 - lat1) * math.Pi / 180.0
    dLon := (lon2 - lon1) * math.Pi / 180.0
    a := math.Sin(dLat/2)*math.Sin(dLat/2) +
	math.Cos(lat1*math.Pi/180.0)*math.Cos(lat2*math.Pi/180.0)*
	    math.Sin(dLon/2)*math.Sin(dLon/2)
    return r * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

// fetchOSRMRoute fetches road-following geometry ([lat, lng] pairs for Leaflet)
// and total road distance in km from OSRM. Returns false if OSRM is unreachable.
func fetchOSRMRoute(waypoints [][]float64) ([][]float64, float64, bool) {
    if len(waypoints) < 2 {
	return waypoints, 0, false
    }

    baseURL := strings.TrimRight(envOr("OSRM_URL", "https://router.project-osrm.org"), "/")
    coords := make([]string, 0, len(waypoints))
    for _, wp := range waypoints {
	coords = append(coords, fmt.Sprintf("%.6f,%.6f", wp[1], wp[0]))
    }

    url := fmt.Sprintf("%s/route/v1/driving/%s?overview=full&geometries=geojson",
	baseURL, strings.Join(coords, ";"))

    resp, err := osrmClient.Get(url)
    if err != nil {
	log.Printf("OSRM request failed: %v", err)
	return nil, 0, false
    }
    defer resp.Body.Close()

    if resp.StatusCode != http.StatusOK {
	log.Printf("OSRM returned HTTP %d", resp.StatusCode)
	return nil, 0, false
    }

    var data osrmRouteResponse
    if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
	log.Printf("OSRM decode failed: %v", err)
	return nil, 0, false
    }
    if data.Code != "Ok" || len(data.Routes) == 0 || len(data.Routes[0].Geometry.Coordinates) < 2 {
	log.Printf("OSRM returned no valid route (code=%s)", data.Code)
	return nil, 0, false
    }

    rawCoords := data.Routes[0].Geometry.Coordinates
    leafletCoords := make([][]float64, 0, len(rawCoords))
    for _, c := range rawCoords {
	if len(c) >= 2 {
	    leafletCoords = append(leafletCoords, []float64{c[1], c[0]})
	}
    }
    distKm := data.Routes[0].Distance / 1000.0
    return leafletCoords, distKm, true
}

func fetchPickingsFromDB() ([]Picking, error) {
    if db == nil {
	return nil, errors.New("database connection is not initialized")
    }

    query := `
        SELECT p.id, p.name, p.state, rp.name AS partner_name,
               rp.partner_latitude, rp.partner_longitude
        FROM stock_picking p
        JOIN res_partner rp ON p.partner_id = rp.id
        WHERE p.id IN (1, 25, 26, 27, 28)
          AND rp.partner_latitude IS NOT NULL
          AND rp.partner_longitude IS NOT NULL
        ORDER BY p.id
    `
    rows, err := db.Query(query)
    if err != nil {
	return nil, fmt.Errorf("query pickings failed: %w", err)
    }
    defer rows.Close()

    var result []Picking
    for rows.Next() {
	var p Picking
	if err := rows.Scan(&p.ID, &p.Name, &p.State, &p.Partner, &p.Lat, &p.Lng); err != nil {
	    continue
	}
	if est, ok := cargoEstimates[p.ID]; ok {
	    p.WeightKg = est.Weight
	    p.VolumeM3 = est.Volume
	} else {
	    p.WeightKg = 50
	    p.VolumeM3 = 0.2
	}
	result = append(result, p)
    }
    if err := rows.Err(); err != nil {
	return nil, fmt.Errorf("rows iteration failed: %w", err)
    }
    return result, nil
}

// compileRouteForVehicle orders assigned pickings using nearest-neighbor, computes LIFO slots,
// and fetches OSRM road geometry starting and ending at the depot.
func compileRouteForVehicle(spec VehicleSpec, assignedPickings []Picking, depot Depot) VehicleRoute {
    remaining := make([]Picking, len(assignedPickings))
    copy(remaining, assignedPickings)

    curLat, curLng := depot.Lat, depot.Lng
    totalDist := 0.0
    totalWeight := 0.0
    totalVol := 0.0
    stops := make([]RouteStop, 0, len(assignedPickings))
    waypoints := make([][]float64, 0, len(assignedPickings)+2)
    waypoints = append(waypoints, []float64{depot.Lat, depot.Lng})

    for order := 1; len(remaining) > 0; order++ {
	bestIdx := 0
	bestDist := haversineKm(curLat, curLng, remaining[0].Lat, remaining[0].Lng)
	for i := 1; i < len(remaining); i++ {
	    d := haversineKm(curLat, curLng, remaining[i].Lat, remaining[i].Lng)
	    if d < bestDist {
		bestDist = d
		bestIdx = i
	    }
	}
	p := remaining[bestIdx]
	remaining = append(remaining[:bestIdx], remaining[bestIdx+1:]...)
	totalDist += bestDist
	totalWeight += p.WeightKg
	totalVol += p.VolumeM3
	stops = append(stops, RouteStop{
	    Sequence:  order,
	    PickingID: p.ID,
	    Name:      p.Name,
	    Partner:   p.Partner,
	    State:     p.State,
	    Lat:       p.Lat,
	    Lng:       p.Lng,
	    WeightKg:  p.WeightKg,
	    VolumeM3:  p.VolumeM3,
	    DistKm:    math.Round(bestDist*100) / 100,
	})
	waypoints = append(waypoints, []float64{p.Lat, p.Lng})
	curLat, curLng = p.Lat, p.Lng
    }
    totalDist += haversineKm(curLat, curLng, depot.Lat, depot.Lng)
    waypoints = append(waypoints, []float64{depot.Lat, depot.Lng})

    routeMode := "straight-fallback"
    routeGeom := waypoints
    if osrmGeom, osrmDist, ok := fetchOSRMRoute(waypoints); ok {
	routeGeom = osrmGeom
	totalDist = osrmDist
	routeMode = "osrm-road"
    }

    n := len(stops)
    for i := range stops {
	loadOrder := n - i
	stops[i].LoadOrder = loadOrder
	stops[i].LoadSlot = fmt.Sprintf("Load #%d / Drop #%d", loadOrder, stops[i].Sequence)
    }

    return VehicleRoute{
	VehicleSpec:   spec,
	SelectedTruck: fmt.Sprintf("%s (%s)", spec.Name, spec.LicensePlate),
	RouteMode:     routeMode,
	TotalWeightKg: math.Round(totalWeight*10) / 10,
	TotalVolumeM3: math.Round(totalVol*100) / 100,
	TotalDistKm:   math.Round(totalDist*100) / 100,
	Stops:         stops,
	RouteGeometry: routeGeom,
    }
}

// buildPlan distributes Odoo pickings across fleet vehicles using first-fit bin packing
// by weight and volume limits (ported from LockBox desktop router.go).
func buildPlan(plate string) (PlanResponse, error) {
    depot := currentDepot()

    pending, err := fetchPickingsFromDB()
    if err != nil {
	return PlanResponse{}, err
    }

    assigned := make(map[int]bool, len(pending))
    var routes []VehicleRoute

    for _, v := range fleetSpecs.Vehicles {
	if len(assigned) >= len(pending) {
	    break
	}

	var vehiclePickings []Picking
	var currWeight, currVol float64

	for _, p := range pending {
	    if assigned[p.ID] {
		continue
	    }

	    exceedsWeight := currWeight+p.WeightKg > v.MaxWeightKg
	    exceedsVolume := currVol+p.VolumeM3 > v.MaxVolumeM3

	    if exceedsWeight || exceedsVolume {
		if len(vehiclePickings) > 0 {
		    continue
		}
	    }

	    vehiclePickings = append(vehiclePickings, p)
	    assigned[p.ID] = true
	    currWeight += p.WeightKg
	    currVol += p.VolumeM3
	}

	if len(vehiclePickings) == 0 {
	    continue
	}

	routes = append(routes, compileRouteForVehicle(v, vehiclePickings, depot))
    }

    var unassigned []Picking
    for _, p := range pending {
	if !assigned[p.ID] {
	    unassigned = append(unassigned, p)
	}
    }

    if len(routes) == 0 {
	return PlanResponse{}, errors.New("no routes could be built from active pickings and fleet specs")
    }

    selected := routes[0]
    cleanPlate := strings.TrimSpace(plate)
    if cleanPlate != "" {
	for _, rt := range routes {
	    if strings.EqualFold(rt.VehicleSpec.LicensePlate, cleanPlate) {
		selected = rt
		break
	    }
	}
    }

    return PlanResponse{
	Engine:        "lockbox_logistics",
	Service:       "lb_logistics",
	RouteMode:     selected.RouteMode,
	GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
	Vehicles:      fleetSpecs.Vehicles,
	Routes:        routes,
	Unassigned:    unassigned,
	SelectedTruck: selected.SelectedTruck,
	VehicleSpec:   selected.VehicleSpec,
	TotalWeightKg: selected.TotalWeightKg,
	TotalVolumeM3: selected.TotalVolumeM3,
	TotalDistKm:   selected.TotalDistKm,
	Depot:         depot,
	Stops:         selected.Stops,
	RouteGeometry: selected.RouteGeometry,
	Note:          "Multi-vehicle first-fit bin packing paired with Odoo PostgreSQL coordinates, fleet_specs.json, and OSRM road geometry.",
    }, nil
}

func renderCargoSVG(stops []RouteStop, totalVol float64) string {
    sorted := make([]RouteStop, len(stops))
    copy(sorted, stops)
    sort.Slice(sorted, func(i, j int) bool {
	return sorted[i].LoadOrder < sorted[j].LoadOrder
    })
    if totalVol <= 0 {
	totalVol = 1
    }

    colors := []string{"#0ea5e9", "#6366f1", "#10b981", "#f59e0b", "#ef4444"}
    const truckX, truckY, truckW, truckH = 10.0, 26.0, 620.0, 120.0

    var blocks strings.Builder
    curX := truckX
    for i, rs := range sorted {
	bw := (rs.VolumeM3 / totalVol) * truckW
	color := colors[i%len(colors)]
	fmt.Fprintf(&blocks, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s" stroke="#ffffff" stroke-width="2"/>`,
	    curX, truckY, bw, truckH, color)
	cx := curX + bw/2
	fmt.Fprintf(&blocks, `<text x="%.1f" y="%.1f" text-anchor="middle" font-size="13" font-weight="bold" fill="#ffffff">Load #%d</text>`,
	    cx, truckY+48, rs.LoadOrder)
	fmt.Fprintf(&blocks, `<text x="%.1f" y="%.1f" text-anchor="middle" font-size="11" fill="#ffffff">Drop #%d</text>`,
	    cx, truckY+68, rs.Sequence)
	fmt.Fprintf(&blocks, `<text x="%.1f" y="%.1f" text-anchor="middle" font-size="11" fill="#ffffff">%.0f kg</text>`,
	    cx, truckY+88, rs.WeightKg)
	curX += bw
    }

    return fmt.Sprintf(`<svg viewBox="0 0 640 160" width="100%%" style="background:#f8fafc;border-radius:6px;border:1px solid #cbd5e1;">
  <text x="10" y="18" font-size="11" font-weight="bold" fill="#334155">&larr; CAB (Load #1 first)</text>
  <text x="630" y="18" text-anchor="end" font-size="11" font-weight="bold" fill="#334155">REAR DOORS (Unload #1 first) &rarr;</text>
  %s
  <rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="none" stroke="#1e293b" stroke-width="2.5"/>
</svg>`, blocks.String(), truckX, truckY, truckW, truckH)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
    w.Header().Set("Content-Type", "application/json")
    w.WriteHeader(status)
    _ = json.NewEncoder(w).Encode(value)
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
    if db == nil {
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{
	    "status": "degraded",
	    "error":  "database not initialized",
	})
	return
    }
    if err := db.Ping(); err != nil {
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{
	    "status": "degraded",
	    "error":  err.Error(),
	})
	return
    }
    writeJSON(w, http.StatusOK, map[string]any{
	"status":  "ok",
	"engine":  "lockbox_logistics",
	"service": "lb_logistics",
    })
}

func handlePlan(w http.ResponseWriter, r *http.Request) {
    plate := r.URL.Query().Get("vehicle")
    plan, err := buildPlan(plate)
    if err != nil {
	log.Printf("buildPlan error: %v", err)
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{
	    "error": err.Error(),
	})
	return
    }
    writeJSON(w, http.StatusOK, plan)
}

func handlePrintSheet(w http.ResponseWriter, r *http.Request) {
    plate := r.URL.Query().Get("vehicle")
    plan, err := buildPlan(plate)
    if err != nil {
	http.Error(w, "Database unavailable: "+err.Error(), http.StatusServiceUnavailable)
	return
    }

    sorted := make([]RouteStop, len(plan.Stops))
    copy(sorted, plan.Stops)
    sort.Slice(sorted, func(i, j int) bool {
	return sorted[i].LoadOrder < sorted[j].LoadOrder
    })

    weightPct := (plan.TotalWeightKg / plan.VehicleSpec.MaxWeightKg) * 100
    volPct := (plan.TotalVolumeM3 / plan.VehicleSpec.MaxVolumeM3) * 100

    data := printPageData{
	Plan:        plan,
	SortedStops: sorted,
	WeightPct:   weightPct,
	VolPct:      volPct,
	WeightClass: warnClass(weightPct),
	VolClass:    warnClass(volPct),
	CargoSVG:    template.HTML(renderCargoSVG(plan.Stops, plan.TotalVolumeM3)),
    }

    w.Header().Set("Content-Type", "text/html; charset=utf-8")
    if err := printTmpl.Execute(w, data); err != nil {
	log.Printf("print template error: %v", err)
    }
}

func warnClass(pct float64) string {
    if pct > 100 {
	return "warn"
    }
    return ""
}

func handleUI(w http.ResponseWriter, r *http.Request) {
    if r.URL.Path != "/" {
	http.NotFound(w, r)
	return
    }
    content, err := templateFS.ReadFile("templates/index.html")
    if err != nil {
	http.Error(w, "UI template missing", http.StatusInternalServerError)
	return
    }
    w.Header().Set("Content-Type", "text/html; charset=utf-8")
    _, _ = w.Write(content)
}

func main() {
    if err := loadFleetSpecs("fleet_specs.json"); err != nil {
	log.Fatalf("startup failed: %v", err)
    }
    initDB()

    listenAddr := envOr("LISTEN_ADDR", ":8096")
    mux := http.NewServeMux()
    mux.HandleFunc("/", handleUI)
    mux.HandleFunc("/print", handlePrintSheet)
    mux.HandleFunc("/health", handleHealth)
    mux.HandleFunc("/api/v1/plan", handlePlan)

    log.Printf("lb_logistics (engine=lockbox_logistics) listening on %s", listenAddr)
    if err := http.ListenAndServe(listenAddr, mux); err != nil {
	log.Fatalf("server error: %v", err)
    }
}