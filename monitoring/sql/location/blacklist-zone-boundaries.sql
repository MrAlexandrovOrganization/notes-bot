-- Draw independent geodesic rings using Location's Earth radius.
WITH zones AS (
    SELECT id, radians(latitude) AS lat, radians(longitude) AS lon,
           radius_m / 6371000.0 AS delta
    FROM public.location_zone_blacklist
), vertices AS (
    SELECT z.*, step, radians(step::double precision) AS bearing
    FROM zones z CROSS JOIN generate_series(0, 360) AS step
), destinations AS (
    SELECT *, asin(least(1.0, greatest(-1.0,
        sin(lat)*cos(delta) + cos(lat)*sin(delta)*cos(bearing)
    ))) AS dest_lat
    FROM vertices
), coordinates AS (
    SELECT id, step, degrees(dest_lat) AS latitude,
           degrees(lon + atan2(sin(bearing)*sin(delta)*cos(lat),
                               cos(delta)-sin(lat)*sin(dest_lat))) AS dest_lon
    FROM destinations
)
SELECT id, step, latitude,
       dest_lon - 360.0*floor((dest_lon + 180.0)/360.0) AS longitude
FROM coordinates
ORDER BY id, step;
