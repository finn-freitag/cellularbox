package com.finnfreitag.cellularbox.telephony

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import com.finnfreitag.cellularbox.GatewayState
import com.finnfreitag.cellularbox.service.GatewayService

/**
 * Triggered when a carrier MMS WAP Push notification arrives, scheduling delayed inbox sweeps
 * so the downloaded MMS is forwarded to the dashboard as soon as the carrier MMSC fetch finishes.
 */
class WapPushReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        GatewayState.log("WAP Push received — awaiting MMS download…")
        GatewayService.nudgeMmsSweep(context)
    }
}
