package com.finnfreitag.cellularbox.service

import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.os.Build
import android.os.PowerManager

/** One-line snapshot of everything that can silently cut a background app off the network. */
object NetDiag {
    @Suppress("DEPRECATION")
    fun describe(context: Context): String {
        val parts = mutableListOf<String>()
        val pm = context.getSystemService(Context.POWER_SERVICE) as? PowerManager
        if (pm != null) {
            parts += if (pm.isInteractive) "screen on" else "screen off"
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
                parts += if (pm.isDeviceIdleMode) "DOZE" else "no doze"
                parts += if (pm.isIgnoringBatteryOptimizations(context.packageName)) "battery-exempt" else "NOT battery-exempt"
            }
            if (pm.isPowerSaveMode) parts += "POWER SAVER ON"
        }
        val cm = context.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager
        if (cm != null) {
            val info = cm.activeNetworkInfo
            parts += when {
                info == null -> "no active network"
                info.isConnected -> "net ${info.typeName}${if (info.subtypeName.isNullOrBlank()) "" else "/" + info.subtypeName}"
                else -> "net ${info.typeName} ${info.detailedState}"
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
                val caps = cm.activeNetwork?.let { cm.getNetworkCapabilities(it) }
                if (caps != null && !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)) {
                    parts += "not validated"
                }
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N &&
                cm.restrictBackgroundStatus == ConnectivityManager.RESTRICT_BACKGROUND_STATUS_ENABLED
            ) {
                parts += "BACKGROUND DATA RESTRICTED"
            }
        }
        return parts.joinToString(", ")
    }
}
