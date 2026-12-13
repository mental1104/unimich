-- 中文名称保持原 kind/ID 顺序，不依赖二进制内置目录，数据仍由原 worker 导入。
-- name: LocalizedGeodataNames :many
SELECT * FROM fork_geodata_name ORDER BY kind,"geonameId";

-- 原 unaccent trigram 字符串匹配与加和排序；LIMIT 保持 20，未添加替代模糊算法。
-- name: SearchGeodataPlaces :many
SELECT id,name,latitude,longitude,"admin1Name","admin2Name" FROM geodata_places
WHERE f_unaccent(name) %>> f_unaccent(sqlc.arg(name)::text)
 OR f_unaccent("admin2Name") %>> f_unaccent(sqlc.arg(name)::text)
 OR f_unaccent("admin1Name") %>> f_unaccent(sqlc.arg(name)::text)
 OR f_unaccent("alternateNames") %>> f_unaccent(sqlc.arg(name)::text)
ORDER BY coalesce(f_unaccent(name) <->>> f_unaccent(sqlc.arg(name)::text),0.1)
 +coalesce(f_unaccent("admin2Name") <->>> f_unaccent(sqlc.arg(name)::text),0.1)
 +coalesce(f_unaccent("admin1Name") <->>> f_unaccent(sqlc.arg(name)::text),0.1)
 +coalesce(f_unaccent("alternateNames") <->>> f_unaccent(sqlc.arg(name)::text),0.1)
LIMIT 20;

-- 中文别名优先，精确别名采用大小写敏感 ANY，包含匹配采用 lower/strpos，保持原排序。
-- name: SearchLocalizedGeodata :many
SELECT g.id,g.name,g.latitude,g.longitude,g."admin1Name",g."admin2Name",l."localizedName",l.country
FROM fork_geodata_name l JOIN geodata_places g ON g.id=l."geonameId"
WHERE l.kind='city' AND EXISTS(SELECT 1 FROM unnest(l.aliases) alias WHERE strpos(lower(alias),lower(sqlc.arg(name)::text))>0)
ORDER BY CASE WHEN sqlc.arg(name)::text=ANY(l.aliases) THEN 0 ELSE 1 END,g.id LIMIT 20;

-- 最近城市只使用原 earth_box 候选及 earth_distance 排序，未增加球面距离二次过滤。
-- name: ReverseGeodataCity :one
SELECT "countryCode",name,"admin1Name" FROM geodata_places
WHERE earth_box(ll_to_earth_public(sqlc.arg(latitude)::float8,sqlc.arg(longitude)::float8),25000) @> ll_to_earth_public(latitude,longitude)
ORDER BY earth_distance(ll_to_earth_public(sqlc.arg(latitude)::float8,sqlc.arg(longitude)::float8),ll_to_earth_public(latitude,longitude)) LIMIT 1;

-- 城市缺失才按原 polygon @> point 回退国家；多边形顺序保持原 LIMIT 1。
-- name: ReverseGeodataCountry :one
SELECT admin_a3 FROM naturalearth_countries WHERE coordinates @> point(sqlc.arg(longitude)::float8,sqlc.arg(latitude)::float8) LIMIT 1;

-- 标记仅包括未删除且经纬度非空的资产；共享相册不会扩大归档可见性，伙伴无需 inTimeline=true。
-- name: MapGeodataMarkers :many
SELECT a.id,e.latitude AS lat,e.longitude AS lon,e.city,e.state,e.country
FROM asset a JOIN asset_exif e ON e."assetId"=a.id AND e.latitude IS NOT NULL AND e.longitude IS NOT NULL
WHERE a."deletedAt" IS NULL
AND (a."ownerId"=sqlc.arg(viewer_id)::uuid
 OR (sqlc.arg(with_partners)::boolean AND EXISTS(SELECT 1 FROM partner p JOIN "user" sender ON sender.id=p."sharedById" AND sender."deletedAt" IS NULL JOIN "user" receiver ON receiver.id=p."sharedWithId" AND receiver."deletedAt" IS NULL WHERE p."sharedById"=a."ownerId" AND p."sharedWithId"=sqlc.arg(viewer_id)::uuid))
 OR (sqlc.arg(with_shared_albums)::boolean AND EXISTS(SELECT 1 FROM album_asset aa JOIN album al ON al.id=aa."albumId" AND al."deletedAt" IS NULL JOIN album_user au ON au."albumId"=al.id AND au."userId"=sqlc.arg(viewer_id)::uuid WHERE aa."assetId"=a.id)))
AND (a.visibility='timeline' OR (sqlc.arg(archived)::boolean AND a."ownerId"=sqlc.arg(viewer_id)::uuid AND a.visibility='archive'))
AND (sqlc.narg(favorite)::boolean IS NULL OR a."isFavorite"=sqlc.narg(favorite)::boolean)
AND (sqlc.narg(after_date)::timestamptz IS NULL OR a."fileCreatedAt">=sqlc.narg(after_date)::timestamptz)
AND (sqlc.narg(before_date)::timestamptz IS NULL OR a."fileCreatedAt"<=sqlc.narg(before_date)::timestamptz)
AND (sqlc.narg(ratings)::integer[] IS NULL OR COALESCE(e.rating,0)=ANY(sqlc.narg(ratings)::integer[]))
ORDER BY a."fileCreatedAt" DESC;
