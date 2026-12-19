local app = import 'LrApplication'
local files = import 'LrFileUtils'
local paths = import 'LrPathUtils'
local tasks = import 'LrTasks'
local dialogs = import 'LrDialogs'
local uuid = import 'LrUUID'
local home = paths.getStandardFilePath('home')
local root = home .. '/Unimich Media/Lightroom/'
local originals = home .. '/NAS/UnimichUUID/Originals/'
local bridge = { root = root }

local function read(path)
    local f = io.open(path, 'rb')
    if not f then return nil end
    local text = f:read('*a')
    f:close()
    return text
end

local function post(path, text)
    local tmp = root .. uuid.generateUUID() .. '.tmp'
    local f = assert(io.open(tmp, 'wb'))
    local wrote = f:write(text)
    local closed = f:close()
    if not wrote or not closed or not files.move(tmp, path) then
        files.delete(tmp)
        error('请等待上一项完成，并确认素材中心正在运行。')
    end
end

local function write(cat, fn)
    local status = cat:withWriteAccessDo('Unimich', fn, { timeout = 10 })
    assert(status == 'executed', '目录正忙，请稍后重试。')
end

local function validID(id)
    return id and #id == 36 and id:match('^%x%x%x%x%x%x%x%x%-%x%x%x%x%-%x%x%x%x%-%x%x%x%x%-%x+$')
end

-- 只从固定只读挂载读取 UUID 文件，不接受任意导入路径。
local function ingest(cat, body)
    local site, name, rows = body:match('^(%x+)\n([^\r\n]+)\n(.+)$')
    assert(site and #site == 64 and site == read(root .. 'site'), '图库不匹配。')
    local list, seen = {}, {}
    for leaf in rows:gmatch('[^\n]+') do
        local id = leaf:match('^([%x%-]+)%.%w+$')
        assert(validID(id) and not seen[id], '素材标识无效。')
        seen[id] = true
        local path = originals .. leaf
        assert(files.exists(path) == 'file', 'NAS 原片不可用。')
        list[#list+1] = { path = path, key = site .. '/' .. id }
    end
    assert(#list > 0)
    local parent, collection
    write(cat, function() parent = assert(cat:createCollectionSet('Unimich', nil, true)) end)
    write(cat, function() collection = assert(cat:createCollection(name, parent, true)) end)
    local photos = {}
    for i, item in ipairs(list) do
        local photo = cat:findPhotoByPath(item.path)
        if not photo then
            write(cat, function() photo = assert(cat:addPhoto(item.path), '无法导入照片。') end)
        end
        local old = photo:getPropertyForPlugin(_PLUGIN, 'source')
        assert(not old or old == item.key, '检测到原片关联冲突。')
        if not old then
            write(cat, function() photo:setPropertyForPlugin(_PLUGIN, 'source', item.key) end)
        end
        photos[i] = photo
        if i % 20 == 0 then tasks.yield() end
    end
    write(cat, function() collection:addPhotos(photos) end)
    local members = {}
    for _, photo in ipairs(collection:getPhotos()) do members[photo.localIdentifier] = true end
    for _, photo in ipairs(photos) do assert(members[photo.localIdentifier], '集合核对失败。') end
    cat:setActiveSources({collection})
    cat:setSelectedPhotos(photos[1], photos)
    return #photos
end

-- Never poll a previous catalog's queue. A full disk may also fail on close.
local function heartbeat(session)
    local active = root .. 'active'
    local old = read(active)
    local mode = old and #old == #session and 'r+b' or 'wb'
    local f = io.open(active, mode)
    if not f then return false end
    local wrote = f:write(session)
    local closed = f:close()
    return wrote and closed and read(active) == session
end

local render
function bridge.listen()
    local session = uuid.generateUUID()
    _G.unimichSession = session
    local cat = app.activeCatalog()
    local request = root .. session .. '.request'
    local reply, message
    while _G.unimichRunning and _G.unimichSession == session do
        local ok, ready = tasks.pcall(function()
            files.createAllDirectories(root)
            return heartbeat(session)
        end)
        if ok and ready and _G.unimichSession == session then
            local body = not reply and read(request)
            if body and #body > 36 then
                local token, data = body:match('^([%x%-]+)\n(.+)$')
                if validID(token) then
                    local success, result = tasks.pcall(ingest, cat, data)
                    reply = root .. token .. '.reply'
                    message = (success and 'OK ' or 'ERROR ') .. tostring(result)
                else
                    files.delete(request)
                end
            end
            if reply and tasks.pcall(post, reply, message) then
                files.delete(request)
                reply, message = nil, nil
            end
            if _G.unimichSession == session and read(root .. 'active') == session then
                require('Annual').poll(cat, session, root, originals, read, validID, write, render)
            end
        end
        tasks.sleep(1)
    end
end

local function source(photo)
    assert(photo, '请先选择照片。')
    local key = photo:getPropertyForPlugin(_PLUGIN, 'source') or ''
    local site, id = key:match('^(%x+)/([%x%-]+)$')
    assert(validID(id) and site == read(root .. 'site'), '请选择当前 Unimich 图库导入的照片。')
    local path = photo:getRawMetadata('path')
    assert(path:sub(1, #originals) == originals and path:sub(#originals+1):match('^([%x%-]+)%.%w+$') == id,
        '原片已重新链接，停止回传。')
    return site, id
end

render = function(photo, destination, previousError)
    local site, id = source(photo)
    local token = uuid.generateUUID()
    local dir = destination and paths.parent(destination) .. '/' .. token or root .. token
    files.createAllDirectories(dir)
    local session = import('LrExportSession') {
        photosToExport = {photo},
        exportSettings = {
            LR_export_destinationType = 'specificFolder', LR_export_destinationPathPrefix = dir,
            LR_export_useSubfolder = false, LR_collisionHandling = 'ask', LR_renamingTokensOn = false,
            LR_format = 'JPEG', LR_jpeg_quality = 0.95, LR_export_colorSpace = 'sRGB',
            LR_size_doConstrain = false, LR_reimportExportedPhoto = false, LR_useWatermark = false,
        },
    }
    for _, rendition in session:renditions() do
        local ok, path = rendition:waitForRender()
        if not ok then
            local reason = 'Lightroom render failed (' .. id .. ', ' .. token .. '): ' .. tostring(path)
            if destination and not previousError and not files.exists(destination) then
                tasks.sleep(2)
                return render(photo, destination, reason)
            end
            error(previousError and previousError .. ' / retry: ' .. reason or reason)
        end
        assert(path and paths.parent(path) == dir, 'Unexpected render path: ' .. tostring(path))
        assert(files.move(path, destination or root .. site .. '_' .. id .. '_' .. token .. '.jpg'))
        files.delete(dir)
        return previousError
    end
    error('没有渲染结果。')
end

function bridge.run(action)
    tasks.startAsyncTask(function()
        local ok, reason = tasks.pcall(function()
            local cat = app.activeCatalog()
            if action == 'pick' then return post(root .. 'action', 'pick') end
            if action == 'view' then
                local site, id = source(cat:getTargetPhoto())
                return post(root .. 'action', site .. '/' .. id)
            end
            assert(cat:getTargetPhoto(), '请先选择要回传的照片。')
            local photos = cat:getTargetPhotos()
            for _, photo in ipairs(photos) do source(photo) end
            if #photos > 1 and dialogs.confirm('Unimich', '将所选 ' .. #photos .. ' 张照片分别保存为新版本？',
                '保存', '取消') ~= 'ok' then return end
            for _, photo in ipairs(photos) do render(photo) end
            dialogs.message('Unimich', '已渲染 ' .. #photos .. ' 张，请到素材中心查看叠放结果。', 'info')
        end)
        if not ok then dialogs.message('Unimich', tostring(reason), 'warning') end
    end)
end

return bridge
