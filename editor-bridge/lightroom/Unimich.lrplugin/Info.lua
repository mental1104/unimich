return {
    LrSdkVersion = 13.0,
    LrToolkitIdentifier = 'local.unimich.lightroom',
    LrPluginName = 'Unimich',
    LrInitPlugin = 'Init.lua',
    LrShutdownPlugin = 'Shutdown.lua',
    LrMetadataProvider = 'Metadata.lua',
    LrLibraryMenuItems = {
        { title = '从 Unimich 选片或导入相簿', file = 'Pick.lua' },
        { title = '在 Unimich 中查看原片', file = 'View.lua' },
    },
    LrExportMenuItems = {
        { title = '保存所选照片为 Unimich 新版本', file = 'Save.lua' },
    },
    VERSION = { major = 1, minor = 0, revision = 0, build = 1 },
}
