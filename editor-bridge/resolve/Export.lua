-- Resolve > 工作区 > 脚本 > Unimich Export。只保存到当前网络项目库，单独渲染成片。
local manager = resolve:GetProjectManager()
local project = assert(manager:GetCurrentProject(), "Open a project")
assert(manager:GetCurrentProjectLibrary().ProjectLibraryType == "Network", "Use your PostgreSQL project library")
local timeline = assert(project:GetCurrentTimeline(), "Select a timeline")
assert(not project:IsRenderingInProgress(), "Render already in progress")
local directory
for track = 1, timeline:GetTrackCount("video") do
    for _, item in ipairs(timeline:GetItemListInTrack("video", track)) do
        local clip = item:GetMediaPoolItem()
        local path = clip and clip:GetClipProperty("File Path") or ""
        local root = path:match("^(.+)/Media/[a-f0-9%-]+/[^/]+$")
        if root and bmd.fileexists(root .. "/selection.tsv") then
            directory = directory or root .. "/Exports"
        end
    end
end
assert(directory, "No Unimich footage in the current timeline")
local preset
for _, name in ipairs(project:GetQuickExportRenderPresets()) do
    if name == "H.264" or name == "H.264 Master" then preset = name; break end
end
assert(preset, "H.264 quick export unavailable")
assert(manager:SaveProject(), "Failed to save network project")
local title = timeline:GetName():gsub("[/:\\%c]", "_")
-- Resolve 的受限脚本环境不能写旁车。只有本地导出名携带标识，选片器入库时移除。
local function stableID(item)
    local id = tostring(item:GetUniqueId()):lower()
    assert(#id == 36 and id:match("^%x+%-%x+%-%x+%-%x+%-%x+$"), "Missing Resolve UUID")
    return id
end
local suffix = "--um-" .. stableID(project) .. "-" .. stableID(timeline)
local version = 1
local function outputName() return string.format("%s-v%03d", title, version) .. suffix end
while bmd.fileexists(directory .. "/" .. outputName() .. ".mp4") or bmd.fileexists(directory .. "/" .. outputName() .. ".mov") do
    version = version + 1
end
local result = project:RenderWithQuickExport(preset, {TargetDir=directory, CustomName=outputName(), EnableUpload=false})
print("Unimich Export", result and result.JobStatus or "failed", directory, outputName())
