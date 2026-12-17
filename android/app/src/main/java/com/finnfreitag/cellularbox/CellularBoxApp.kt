package com.finnfreitag.cellularbox

import android.app.Application

class CellularBoxApp : Application() {
    override fun onCreate() {
        super.onCreate()
        instance = this
        GatewayState.init(this)
        val previous = Thread.getDefaultUncaughtExceptionHandler()
        Thread.setDefaultUncaughtExceptionHandler { thread, e ->
            try {
                val where = e.stackTrace.take(6).joinToString(" < ") { "${it.className.substringAfterLast('.')}.${it.methodName}:${it.lineNumber}" }
                GatewayState.log("CRASH in ${thread.name}: ${e.javaClass.name}: ${e.message} at $where")
            } catch (_: Throwable) {
            }
            previous?.uncaughtException(thread, e)
        }
    }

    companion object {
        lateinit var instance: CellularBoxApp
            private set
    }
}
