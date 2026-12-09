package postgres

import "fmt"

// mediaSearchPredicate 为 field/value 返回源码中固定的分类条件；尺寸仅来自受控枚举，不能拼接用户文本。
func mediaSearchPredicate(field, value string) (string, bool) {
	switch field {
	case "isScreenshot":
		return `coalesce(asset.type='IMAGE' AND asset.width=1179 AND asset.height=2556,false)`, true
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
