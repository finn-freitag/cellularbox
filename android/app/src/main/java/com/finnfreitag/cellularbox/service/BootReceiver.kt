package com.finnfreitag.cellularbox.service

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import com.finnfreitag.cellularbox.GatewayState
import com.finnfreitag.cellularbox.config.Prefs

class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        val action = intent?.action ?: return
        if (action == Intent.ACTION_BOOT_COMPLETED || action == Intent.ACTION_MY_PACKAGE_REPLACED) {
            val prefs = Prefs(context)
            if (prefs.serviceEnabled && prefs.isConfigured()) {
                GatewayState.log("Boot completed — auto-starting CellularBox gateway")
                GatewayService.start(context)
            }
        }
    }
}
