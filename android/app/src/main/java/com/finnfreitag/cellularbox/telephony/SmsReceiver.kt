package com.finnfreitag.cellularbox.telephony

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.provider.Telephony
import com.finnfreitag.cellularbox.GatewayState
import com.finnfreitag.cellularbox.config.Prefs
import com.finnfreitag.cellularbox.service.GatewayService
import com.finnfreitag.cellularbox.store.OfflineQueueDb
import org.json.JSONObject
import java.util.UUID

class SmsReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        if (intent?.action != Telephony.Sms.Intents.SMS_RECEIVED_ACTION) return
        val msgs = Telephony.Sms.Intents.getMessagesFromIntent(intent)
        if (msgs.isNullOrEmpty()) return

        // Group multipart segments by originating sender address in case two messages arrive simultaneously
        val grouped = LinkedHashMap<String, MutableList<String>>()
        for (sms in msgs) {
            val sender = sms.displayOriginatingAddress ?: sms.originatingAddress ?: "Unknown"
            val text = sms.displayMessageBody ?: sms.messageBody ?: ""
            grouped.getOrPut(sender) { mutableListOf() }.add(text)
        }

        val prefs = Prefs(context)
        val ownNumber = SimHelper.collectTelemetry(context, prefs).phoneNumber
        val db = OfflineQueueDb.get(context)

        for ((sender, parts) in grouped) {
            val fullBody = parts.joinToString("")
            val uid = "sms-${UUID.randomUUID()}"
            val json = JSONObject().apply {
                put("type", "sms_received")
                put("uid", uid)
                put("from", sender)
                put("to", ownNumber)
                put("body", fullBody)
                put("parts_count", parts.size)
            }.toString()

            db.enqueueFrame(uid, "sms_received", json)
            GatewayState.log("SMS <- $sender (${fullBody.length} chars)")
        }

        GatewayService.nudgeFlush(context)
    }
}
