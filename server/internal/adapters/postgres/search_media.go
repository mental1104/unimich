package postgres

import "fmt"

// mediaSearchPredicate 为 field/value 返回源码中固定的分类条件；尺寸仅来自受控枚举，不能拼接用户文本。
func mediaSearchPredicate(field, value string) (string, bool) {
	switch field {
	case "forkPhotoVersionsOverThree":
		return photoVersionPredicate("3"), true
	case "forkLightroomResult", "forkAffinityResult":
		// 与 editor-bridge/selection/version.go 的回传标记一致。版本 ID 对应成片，assetId 指向原片。
		marker := `v.editor='other' AND v.note='Affinity'`
		if field == "forkLightroomResult" {
			// 年度选片器把编辑编号和校验摘要写入备注，用于恢复和回传去重。
			marker = `(v.editor='other' AND v.note='Lightroom Classic') OR
 (v.editor='lightroom' AND v.note ~ '^LR [0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12} [0-9a-f]{64}$')`
		}
		return fmt.Sprintf(`(asset.type='IMAGE' AND EXISTS (SELECT 1 FROM fork_photo_edit_version v
 WHERE v.id=asset.id AND v."ownerId"=asset."ownerId" AND v.kind='upload'
 AND (%s) AND v."committedAt" IS NOT NULL))`, marker), true
	case "isScreenshot":
		return `coalesce(asset.type='IMAGE' AND asset.width=1179 AND asset.height=2556,false)`, true
	case "forkIphoneScreenshot":
		return appleScreenshotPredicate("(1125,2436),(1179,2556),(1242,2208),(1170,2532),(1242,2688),(1284,2778),(1290,2796),(1206,2622),(1320,2868),(828,1792),(750,1334)", true), true
	case "forkIpadScreenshot":
		return appleScreenshotPredicate("(768,1024),(1668,2224),(1668,2388),(1536,2048),(1620,2160),(1640,2360),(1488,2266),(2048,2732),(1668,2420),(2064,2752)", false), true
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

const tallPortrait = "(asset.width BETWEEN 360 AND 1800 AND asset.height BETWEEN asset.width*2.14 AND asset.width*2.19)"

// 两个智能相簿只看图片尺寸。历史窄长竖图也归入手机，平板只接受明确的屏幕尺寸。
func appleScreenshotPredicate(sizes string, includeTallPortrait bool) string {
	screen := "(least(asset.width,asset.height),greatest(asset.width,asset.height)) IN (" + sizes + ")"
	if includeTallPortrait {
		screen += " OR " + tallPortrait
	}
	return "coalesce(asset.type='IMAGE' AND (" + screen + "),false)"
}

// 先按可见范围统计版本。threshold 是绑定占位符或旧版固定值；单张未堆叠照片含原片一个版本。
func photoVersionPredicate(threshold string) string {
	return `(asset.type='IMAGE' AND asset."deletedAt" IS NULL AND asset.visibility IN ('timeline','archive')
 AND (` + threshold + `=0 OR (asset."stackId" IS NOT NULL AND (asset."stackId",asset."ownerId",asset.visibility) IN (
 SELECT v."stackId",v."ownerId",v.visibility FROM asset v
 WHERE v."stackId" IS NOT NULL AND v.type='IMAGE' AND v."deletedAt" IS NULL AND v.visibility IN ('timeline','archive')
 GROUP BY v."stackId",v."ownerId",v.visibility HAVING count(*) > ` + threshold + `))))`
}
