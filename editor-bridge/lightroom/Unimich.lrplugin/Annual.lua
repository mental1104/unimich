local files = import 'LrFileUtils'
local paths = import 'LrPathUtils'
local tasks = import 'LrTasks'

local function decode(body)
    local lines = body:gmatch('([^\n]+)\n')
    local function item(depth)
        assert(depth < 64, 'Develop nesting too deep')
        local line = assert(lines())
        local tag, value = line:sub(1,1), line:sub(2)
        if tag == 'n' then return assert(tonumber(value)) end
        if tag == 'b' then return value == '1' end
        if tag == 's' then
            return (value:gsub('%x%x', function(s) return string.char(tonumber(s, 16)) end))
        end
        assert(tag == 't')
        local result = {}
        for i=1,tonumber(value) do
            local key = item(depth+1)
            result[key] = item(depth+1)
        end
        return result
    end
    local settings = item(0)
    assert(not lines() and type(settings) == 'table' and next(settings))
    return settings
end

local function json(v)
    local kind = type(v)
    if kind == 'boolean' then return tostring(v) end
    if kind == 'number' then
        assert(math.abs(v) < math.huge)
        return string.format('%.17g', v)
    end
    if kind == 'string' then
        return '"' .. v:gsub('[%c"\\]', function(c)
            return string.format('\\u%04x', string.byte(c))
        end) .. '"'
    end
    assert(kind == 'table', 'Unsupported setting type ' .. kind)
    local out = {}
    if #v > 0 then
        for k in pairs(v) do
            assert(type(k)=='number' and k>=1 and k<=#v and k%1==0, 'Mixed table')
        end
        for i=1,#v do out[i] = json(v[i]) end
        return '[' .. table.concat(out, ',') .. ']'
    end
    for k,val in pairs(v) do
        assert(type(k)=='string')
        out[#out+1] = json(k) .. ':' .. json(val)
    end
    table.sort(out)
    return '{' .. table.concat(out, ',') .. '}'
end

local function save(path, data)
    local tmp = path .. '.tmp'
    local f = assert(io.open(tmp, 'wb'))
    assert(f:write(data))
    assert(f:close())
    assert(files.move(tmp, path), 'Cannot save ' .. path)
end

local function poll(cat, session, root, originals, read, validID, write, render)
    local pending = root .. session .. '.annual'
    local edit = read(pending)
    if not edit then return end
    if validID(edit) then
        local dir = root .. 'annual/' .. edit .. '/'
        if not read(dir .. 'started') then
            local ok, reason = tasks.pcall(function()
                local request = assert(read(dir .. 'request'))
                local site, catalog, leaf, token, raw = request:match(
                    '^(%x+)\n([^\n]+)\n([^\n]+)\n([%x%-]+)\n(.+)$')
                assert(token == edit and site == read(root .. 'site'), 'Wrong site or edit')
                assert(catalog == cat:getPath(), 'Active catalog mismatch: ' .. cat:getPath())
                local id = leaf:match('^([%x%-]+)%.%w+$')
                assert(validID(id))
                local path = originals .. leaf
                local photo = assert(cat:findPhotoByPath(path), 'Import through picker first')
                assert(photo:getPropertyForPlugin(_PLUGIN, 'source') == site .. '/' .. id)
                assert(photo:getRawMetadata('path') == path and files.exists(path) == 'file')
                local settings = decode(raw)
                save(dir .. 'started', edit)
                save(dir .. 'before.json', json(photo:getDevelopSettings()))
                local label = 'Unimich ' .. edit
                write(cat, function() assert(photo:createDevelopSnapshot(label .. ' before', false)) end)
                write(cat, function() photo:applyDevelopSettings(settings, label, true) end)
                tasks.yield()
                write(cat, function() assert(photo:createDevelopSnapshot(label, false)) end)
                local actual = json(photo:getDevelopSettings())
                save(dir .. 'develop.json', actual)
                render(photo, dir .. 'result.jpg')
                assert(actual == json(photo:getDevelopSettings()), 'Settings changed during export')
                save(dir .. 'done', edit)
            end)
            if not ok then
                tasks.pcall(save, dir .. 'error', tostring(reason))
            end
        end
    end
    files.delete(pending)
end

return { poll = poll }
