-- Resolve > Workspace > Scripts > Unimich
-- 仅匹配当前素材箱中带同一素材 ID 的路径，迁移后重新运行即可重连。
local function run()
    local project = assert(resolve:GetProjectManager():GetCurrentProject(), "Open a project first")
    local pool = project:GetMediaPool()
    local existing = {}
    for _, clip in ipairs(pool:GetCurrentFolder():GetClipList()) do
        local path = clip:GetClipProperty("File Path") or ""
        local id = path:match("/Media/([a-f0-9%-]+)/[^/]+$")
        if id then
            assert(not existing[id], "Ambiguous clips for asset " .. id)
            existing[id] = clip
        end
    end
    local added, linked, skipped = 0, 0, 0
    local last
    for _, line in ipairs(lines) do
        local id, name = line:match("^([a-f0-9%-]+)\tMedia/[%da-f%-]+/([^/]+)$")
        assert(id and name ~= "." and name ~= ".." and line == id .. "\tMedia/" .. id .. "/" .. name, "Invalid selection")
        local directory = root .. "/Media/" .. id
        local path = directory .. "/" .. name
        assert(bmd.fileexists(path), "Missing asset " .. id)
        local clip = existing[id]
        if not clip then
            local items = pool:ImportMedia({path})
            assert(items and #items == 1, "Import failed " .. id)
            clip = items[1]
            added = added + 1
        elseif clip:GetClipProperty("File Path") ~= path then
            assert(pool:RelinkClips({clip}, directory), "Relink failed " .. id)
            linked = linked + 1
        else
            skipped = skipped + 1
        end
        assert(clip:GetClipProperty("File Path") == path, "Unexpected path " .. id)
        last = clip
    end
    if last then pool:SetSelectedClip(last) end
    return string.format("Imported %d, relinked %d, unchanged %d", added, linked, skipped)
end
print("Unimich: " .. run())
