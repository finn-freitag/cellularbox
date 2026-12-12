package com.finnfreitag.cellularbox

import android.app.Application

class CellularBoxApp : Application() {
    override fun onCreate() {
        super.onCreate()
        instance = this
    }

    companion object {
        lateinit var instance: CellularBoxApp
            private set
    }
}
