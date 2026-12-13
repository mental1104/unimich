package postgres

import "fmt"

// mediaSearchPredicate 为 field/value 返回源码中固定的分类条件；尺寸仅来自受控枚举，不能拼接用户文本。
func mediaSearchPredicate(field, value string) (string, bool) {
	switch field {
	case "isScreenshot":
		return `coalesce(asset.type='IMAGE' AND asset.width=1179 AND asset.height=2556,false)`, true
	case "forkIphoneScreenshot":
		return appleScreenshotPredicate(true, "(1125,2436),(1179,2556),(1242,2208),(1170,2532),(1242,2688),(1284,2778),(1290,2796),(1206,2622),(1320,2868),(828,1792),(750,1334)"), true
	case "forkIpadScreenshot":
		return appleScreenshotPredicate(false, "(768,1024),(1668,2224),(1668,2388),(1536,2048),(1620,2160),(1640,2360),(1488,2266),(2048,2732),(1668,2420),(2064,2752)"), true
	case "isDeltaScreenshot":
		return `coalesce(asset.type='IMAGE' AND asset.width=1680 AND asset.height=1120,false)`, true
	case "isSteamScreenshot":
		return `coalesce(asset.type='IMAGE' AND asset.width=2560 AND asset.height=1440,false)`, true
	case "isNintendo3dsScreenshot":
		return `coalesce(asset.type='IMAGE' AND asset.width=400 AND asset.height=240,false)`, true
	case "isSwitchScreenshot":
		return `coalesce(asset.type='IMAGE' AND ((asset.width=1280 AND asset.height=720) OR (asset.width=1920 AND asset.height=1080)) AND EXISTS(SELECT 1 FROM asset_exif e WHERE e."assetId"=asset.id AND (btrim(e.make) ILIKE 'Nintendo co., ltd' OR btrim(e.model) ILIKE 'Nintendo co., ltd')),false)`, true
	case "isPhoneVideo":
		return `coalesce(asset.type='VIDEO' AND asset.width>0 AND asset.height>0 AND (asset.width::bigint*9=asset.height::bigint*16 OR asset.width::bigint*16=asset.height::bigint*9 OR asset.width::bigint*3=asset.height::bigint*4 OR asset.width::bigint*4=asset.height::bigint*3) AND EXISTS(SELECT 1 FROM asset_exif e WHERE e."assetId"=asset.id AND (btrim(e.make) ILIKE 'Apple%' OR btrim(e.model) ILIKE 'Apple%')),false)`, true
	case "isPanorama":
		return `asset.type IN ('IMAGE','VIDEO') AND ((asset.type='IMAGE' AND asset."originalFileName" ~* '[.]insp$') OR (asset.type='VIDEO' AND asset."originalFileName" ~* '[.]insv$') OR EXISTS(SELECT 1 FROM asset_exif e WHERE e."assetId"=asset.id AND (upper(e."projectionType")='EQUIRECTANGULAR' OR (nullif(e."projectionType",'') IS NULL AND asset.type='IMAGE' AND asset."originalFileName" ~* '[.]jpe?g$' AND e.make='Arashi Vision' AND e.model='Insta360 X5' AND e."exifImageWidth"=11904 AND e."exifImageHeight"=5952))))`, true
	case "resolution":
		dimensions := [][2]int{}
		switch value {
		case "720p":
			dimensions = append(dimensions, [2]int{1280, 720})
		case "1080p":
			dimensions = append(dimensions, [2]int{1920, 1080})
		case "2k":
			dimensions = append(dimensions, [2]int{2560, 1440})
		case "4k":
			dimensions = append(dimensions, [2]int{3840, 2160}, [2]int{4096, 2160})
		default:
			return "", false
		}
		condition := ""
		for _, size := range dimensions {
			if condition != "" {
				condition += " OR "
			}
			condition += fmt.Sprintf("(asset.width=%d AND asset.height=%d) OR (asset.width=%d AND asset.height=%d)", size[0], size[1], size[1], size[0])
		}
		return "coalesce(asset.type IN ('IMAGE','VIDEO') AND (" + condition + "),false)", true
	}
	return "", false
}

// 固定尺寸来自上方枚举。历史无型号竖图允许按接近 19.5:9 的全屏比例归入手机，
// 不把游戏机和普通视频常用的 16:9 仅凭文件名或比例归入。
func appleScreenshotPredicate(phone bool, sizes string) string {
	screen := "(least(asset.width,asset.height),greatest(asset.width,asset.height)) IN (" + sizes + ")"
	portrait := "false"
	// 旧 iPad 的 4:3 尺寸也常用于相片，转存的 JPEG/HEIC 需同时满足编号和无相机信息。
	legacy := `(asset."originalFileName" ~* '^IMG_[0-9]+([_ ][(]?[0-9]+[)]?)*[.](jpe?g|heic)$'
 AND shot.iso IS NULL AND shot."exposureTime" IS NULL AND shot."focalLength" IS NULL)`
	if phone {
		portrait = "(asset.width BETWEEN 360 AND 1800 AND asset.height BETWEEN asset.width*2.14 AND asset.width*2.19)"
		legacy = portrait
	}
	return `coalesce(asset.type='IMAGE' AND (` + screen + ` OR ` + portrait + `)
 AND EXISTS (SELECT 1 FROM asset_exif shot WHERE shot."assetId"=asset.id AND (
 btrim(shot.description) ILIKE 'Screenshot' OR (
 nullif(btrim(shot.model),'') IS NULL AND nullif(btrim(shot."lensModel"),'') IS NULL AND shot."fNumber" IS NULL
 AND (asset."originalFileName" ~* '^IMG_[0-9]+([_ ][(]?[0-9]+[)]?)*[.]png$'
 OR (` + legacy + ` AND nullif(btrim(shot.make),'') IS NULL))
 ))),false)`
}
