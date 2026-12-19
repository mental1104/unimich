-- Lua 5.1，模拟 Lightroom 目录、文件和渲染，不能代替本机验收。
package.path = 'lightroom/Unimich.lrplugin/?.lua;' .. package.path
local root = '/test/Unimich Media/Lightroom/'
local site = string.rep('1',64)
local token = '00000000-0000-4000-8000-000000000001'
local id = '00000000-0000-4000-8000-000000000002'
local disk, photos, selected, added = {}, {}, {}, 0
local cat, collection = {}, {}
_PLUGIN = {}
function cat:withWriteAccessDo(_,fn) fn(); return 'executed' end
function cat:createCollectionSet(name) assert(name=='Unimich'); return {} end
function cat:createCollection(name) assert(name=='山景'); return collection end
function cat:findPhotoByPath(path) return photos[path] end
function cat:addPhoto(path)
    added = added + 1
    local photo = { localIdentifier=added, path=path }
    function photo:setPropertyForPlugin(_,k,v) self[k]=v end
    function photo:getPropertyForPlugin(_,k) return self[k] end
    function photo:getRawMetadata(k) return self[k] end
    photos[path]=photo
    return photo
end
function collection:addPhotos(list) self.list=list end
function collection:getPhotos() return self.list end
function cat:setActiveSources(list) assert(list[1]==collection) end
function cat:setSelectedPhotos(first,list) assert(first==list[1]); selected=list end
function cat:getTargetPhoto() return selected[1] end
function cat:getTargetPhotos() return selected end
local files = {
    createAllDirectories=function() end, exists=function(p) if disk[p] or p:find('Originals') then return 'file' end end,
    delete=function(path) disk[path]=nil end,
    move=function(a,b) assert(not disk[b]); disk[b]=assert(disk[a]); disk[a]=nil; return true end,
}
local warning, failures
local sdk = {
    LrApplication={activeCatalog=function() return cat end}, LrFileUtils=files,
    LrPathUtils={getStandardFilePath=function() return '/test' end,parent=function(p) return p:match('(.+)/') end},
    LrTasks={pcall=pcall,yield=function() end,sleep=function() unimichRunning=false end,startAsyncTask=function(fn) fn() end},
    LrDialogs={message=function(_,text,kind) if kind=='warning' then warning=text end end},
    LrUUID={generateUUID=function() return token end},
    LrExportSession=function(opts)
        local path=opts.exportSettings.LR_export_destinationPathPrefix..'/test.jpg'
        assert(opts.photosToExport[1]==selected[1] and opts.exportSettings.LR_format=='JPEG')
        return {renditions=function() return ipairs({{waitForRender=function()
            if failures and failures > 0 then
                failures=failures-1
                return false,'SDK error '..failures
            end
            disk[path]='rendered'
            return true,path
        end}}) end}
    end,
}
function import(name) return assert(sdk[name]) end
io.open=function(path,mode)
    if mode=='rb' and not disk[path] then return nil end
    return {read=function() return disk[path] end, write=function(_,v) disk[path]=v; return true end, close=function() return true end}
end
local bridge=require 'Bridge'
disk[root..'site']=site
local function request(rows,hash)
    unimichRunning=true
    disk[root..token..'.request']=token..'\n'..(hash or site)..'\n山景\n'..rows..'\n'
    disk[root..token..'.reply']=nil
    bridge.listen()
    return assert(disk[root..token..'.reply'])
end
assert(request('../bad.jpg'):match('^ERROR'))
assert(request(id..'.jpg',string.rep('0',64)):match('^ERROR'))
assert(request(id..'.jpg\n'..id..'.jpg'):match('^ERROR'))
assert(added==0)
assert(request(id..'.jpg\n'..token..'.png')=='OK 2')
assert(request(id..'.jpg')=='OK 1' and added==2)
bridge.run('view')
assert(disk[root..'action']==site..'/'..id)
bridge.run('save')
assert(disk[root..site..'_'..id..'_'..token..'.jpg']=='rendered' and not warning)
selected[1].path='/other/'..id..'.jpg'
bridge.run('save')
assert(warning and warning:find('重新链接'))
print('Lightroom simulated import, repeat, export and relink checks passed')

assert(request(id..'.jpg')=='OK 1')
local photo=selected[1]
photo.path='/test/NAS/UnimichUUID/Originals/'..id..'.jpg'
local settings, snapshots={}, {}
function cat:getPath() return '/test/annual.lrcat' end
function photo:getDevelopSettings() return settings end
function photo:createDevelopSnapshot(label,replace)
    assert(not replace and not snapshots[label])
    snapshots[label]=settings
    return true
end
function photo:applyDevelopSettings(t) settings=t end
local function annual(edit, catalog)
    local dir=root..'annual/'..edit..'/'
    disk[root..token..'.annual']=edit
    disk[dir..'request']=site..'\n'..catalog..'\n'..id..'.jpg\n'..edit..'\n'..
        't3\ns4578706f7375726532303132\nn0.5\ns61\nt2\nn1\nb1\nn2\ns22\ns62\ns\n'
    unimichRunning=true
    bridge.listen()
    assert(not disk[root..token..'.annual'])
    return dir
end
local bad=annual(id,'/other.lrcat')
assert(disk[bad..'error']:find('mismatch') and not next(snapshots))
failures=1
local d=annual(token,cat:getPath())
assert(disk[d..'retry.txt']:find('SDK error 0'))
assert(disk[d..'done']==token,disk[d..'error'])
assert(disk[d..'result.jpg']=='rendered')
assert(disk[d..'develop.json']=='{"Exposure2012":0.5,"a":[true,"\\u0022"],"b":""}')
assert(snapshots['Unimich '..token]==settings)
assert(snapshots['Unimich '..token..' before']~=settings)
annual(token,cat:getPath())
assert(not disk[d..'error'])
print('Annual snapshot, export, repeat and catalog guard checks passed')

failures=2
local failed=annual('00000000-0000-4000-8000-000000000003',cat:getPath())
assert(not disk[failed..'done'] and disk[failed..'error']:find('SDK error 1.*retry:.*SDK error 0'))
print('Transient and persistent export failure checks passed')

-- Simulate full disk on open, write, close and reply publication, then recovery.
local baseOpen, ticks, imports = io.open, 0, 0
local oldRequest = root .. id .. '.request'
disk[oldRequest] = 'stale'
disk[root .. 'active'] = id
function collection:addPhotos(list) imports=imports+1; self.list=list end
io.open=function(path,mode)
    if path==root..'active' and mode~='rb' then
        assert(mode=='r+b')
        if ticks==0 then return nil,'no space' end
        if ticks==1 then return {write=function() return nil end,close=function() return true end} end
        if ticks==2 then return {write=function() return true end,close=function() return nil end} end
    end
    if path==root..token..'.tmp' and ticks==3 then return nil,'no space' end
    return baseOpen(path,mode)
end
sdk.LrTasks.sleep=function()
    ticks=ticks+1
    if ticks<=3 then assert(imports==0 and disk[root..'active']==id) end
    if ticks==4 then assert(imports==1 and not disk[root..token..'.reply']) end
    if ticks>=5 then unimichRunning=false end
end
assert(request(id..'.jpg')=='OK 1')
assert(imports==1 and disk[oldRequest]=='stale' and disk[root..'active']==token)
print('Heartbeat recovery and session isolation checks passed')
