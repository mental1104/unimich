//
//  UnimichApp.swift
//  Unimich
//
//  Created by Ender Wang on 9/25/26.
//

import SwiftUI

@main
struct UnimichApp: App {
    @UIApplicationDelegateAdaptor(UnimichAppDelegate.self) private var appDelegate

    init() {
        #if DEBUG
            StartupReadinessTrace.prepareLaunch()
        #endif
    }

    var body: some Scene {
        WindowGroup {
            ContentView()
        }
    }
}
