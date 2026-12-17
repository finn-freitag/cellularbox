package com.finnfreitag.cellularbox.service

import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.os.Build
import android.os.PowerManager
import android.net.wifi.WifiManager
import android.provider.Settings
import android.telephony.TelephonyManager
import com.finnfreitag.cellularbox.telephony.SimHelper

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

    /**
     * Radio snapshot logged with every SMS and Wi-Fi loss: cellular technology, signal, mobile data,
     * Wi-Fi link and the "keep Wi-Fi on during sleep" policy. Helps spot radio coexistence problems
     * (e.g. Wi-Fi dropping right after an SMS goes out over LTE).
     */
    @Suppress("DEPRECATION")
    fun describeRadio(context: Context): String {
        val parts = mutableListOf<String>()
        try {
            val tm = context.getSystemService(Context.TELEPHONY_SERVICE) as? TelephonyManager
            if (tm != null) {
                parts += "cell ${networkTypeName(tm.networkType)}"
                val dbm = SimHelper.readSignalDbm(context)
                if (dbm != 0) parts += "$dbm dBm"
                parts += when (tm.dataState) {
                    TelephonyManager.DATA_CONNECTED -> "mobile data on"
                    TelephonyManager.DATA_CONNECTING -> "mobile data connecting"
                    TelephonyManager.DATA_SUSPENDED -> "mobile data suspended"
                    else -> "mobile data off"
                }
            }
        } catch (_: Exception) {
        }
        try {
            val wm = context.applicationContext.getSystemService(Context.WIFI_SERVICE) as? WifiManager
            if (wm != null) {
                if (!wm.isWifiEnabled) {
                    parts += "Wi-Fi OFF"
                } else {
                    val info = wm.connectionInfo
                    parts += if (info != null && info.networkId != -1) {
                        "Wi-Fi ${info.rssi} dBm ${info.linkSpeed} Mbps ${info.frequency.takeIf { it > 0 }?.let { "$it MHz" } ?: ""}".trim()
                    } else {
                        "Wi-Fi ${info?.supplicantState ?: "not associated"}"
                    }
                }
            }
        } catch (_: Exception) {
        }
        try {
            val policy = Settings.Global.getInt(context.contentResolver, Settings.Global.WIFI_SLEEP_POLICY, -1)
            when (policy) {
                Settings.Global.WIFI_SLEEP_POLICY_DEFAULT -> parts += "WI-FI SLEEPS WHEN SCREEN OFF"
                Settings.Global.WIFI_SLEEP_POLICY_NEVER_WHILE_PLUGGED -> parts += "Wi-Fi sleep: only when unplugged"
            }
        } catch (_: Exception) {
        }
        return parts.joinToString(", ")
    }

    private fun networkTypeName(type: Int): String = when (type) {
        TelephonyManager.NETWORK_TYPE_LTE -> "LTE"
        TelephonyManager.NETWORK_TYPE_HSPAP -> "HSPA+"
        TelephonyManager.NETWORK_TYPE_HSPA, TelephonyManager.NETWORK_TYPE_HSDPA, TelephonyManager.NETWORK_TYPE_HSUPA -> "HSPA"
        TelephonyManager.NETWORK_TYPE_UMTS -> "UMTS"
        TelephonyManager.NETWORK_TYPE_EDGE -> "EDGE"
        TelephonyManager.NETWORK_TYPE_GPRS -> "GPRS"
        TelephonyManager.NETWORK_TYPE_GSM -> "GSM"
        TelephonyManager.NETWORK_TYPE_UNKNOWN -> "unknown"
        else -> "type $type"
    }
}
