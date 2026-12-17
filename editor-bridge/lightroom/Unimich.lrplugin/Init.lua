_G.unimichRunning = true
local tasks = import 'LrTasks'
tasks.startAsyncTask(function()
    local ok, reason = tasks.pcall(function() require('Bridge').listen() end)
    if not ok then import('LrDialogs').message('Unimich', tostring(reason), 'warning') end
end)
