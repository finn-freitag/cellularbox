package com.finnfreitag.cellularbox.telephony

import android.app.Activity
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.telephony.SmsManager
import com.finnfreitag.cellularbox.GatewayState
import com.finnfreitag.cellularbox.service.GatewayService
import com.finnfreitag.cellularbox.service.NetDiag
import com.finnfreitag.cellularbox.store.OfflineQueueDb
import org.json.JSONObject
import java.io.File
import java.util.UUID

class SmsStatusReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        if (intent == null) return
        val msgId = intent.getStringExtra("message_id") ?: return
        val totalParts = intent.getIntExtra("total_parts", 1)

        when (intent.action) {
            SmsSender.ACTION_SMS_SENT -> {
                val ok = resultCode == Activity.RESULT_OK
                val errDesc = if (ok) "" else describeSmsError(resultCode, intent)
                val elapsed = SmsSender.elapsedSinceSend(msgId)
                if (!ok) {
                    GatewayState.log("SMS $msgId radio FAILED $elapsed: $errDesc [${NetDiag.describeRadio(context)}]")
                }
                val finalResult = SmsSender.onPartSent(msgId, totalParts, ok, errDesc) ?: return
                if (finalResult.first == "sent") {
                    GatewayState.log("SMS $msgId sent by radio $elapsed")
                }
                enqueueStatus(context, msgId, finalResult.first, finalResult.second, totalParts)
            }

            SmsSender.ACTION_SMS_DELIVERED -> {
                GatewayState.log("SMS $msgId delivery report ${SmsSender.elapsedSinceSend(msgId)} (result $resultCode)")
                SmsSender.forgetSendTime(msgId)
                if (resultCode == Activity.RESULT_OK) {
                    enqueueStatus(context, msgId, "delivered", "", totalParts)
                }
            }

            SmsSender.ACTION_MMS_SENT -> {
                val elapsed = MmsSender.elapsedSinceSend(msgId)
                val firstResult = MmsSender.onResult(msgId)
                intent.getStringExtra("pdu_path")?.let { path ->
                    try {
                        File(path).delete()
                    } catch (_: Exception) {
                    }
                }
                val ok = resultCode == Activity.RESULT_OK
                val status = if (ok) "sent" else "failed"
                val err = if (ok) "" else {
                    val httpErr = intent.getIntExtra(SmsManager.EXTRA_MMS_HTTP_STATUS, 0)
                    if (httpErr != 0) "MMSC HTTP $httpErr (code $resultCode)" else describeMmsError(resultCode)
                }
                GatewayState.log("MMS $msgId result from MMS service $elapsed: $status $err".trim())
                // A late success still corrects an earlier watchdog "failed"; a late failure is ignored.
                if (firstResult || ok) {
                    enqueueStatus(context, msgId, status, err, totalParts)
                }
            }
        }
    }

    companion object {
        fun enqueueStatus(context: Context, messageId: String, status: String, error: String, parts: Int) {
            val uid = "st-${UUID.randomUUID()}"
            val json = JSONObject().apply {
                put("type", "message_status")
                put("uid", uid)
                put("message_id", messageId)
                put("status", status)
                put("error", error)
                put("parts_count", parts)
            }.toString()
            OfflineQueueDb.get(context).enqueueFrame(uid, "message_status", json)
            GatewayService.nudgeFlush(context)
        }
    }

    private fun describeMmsError(code: Int): String {
        val text = when (code) {
            1 -> "Unspecified MMS error"
            2 -> "Invalid MMS APN settings on the phone"
            3 -> "Could not connect to the carrier's MMS network (mobile data off or wrong MMS APN)"
            4 -> "MMS server (MMSC) HTTP failure"
            5 -> "I/O error while sending MMS"
            6 -> "Temporary MMS failure, retry later"
            7 -> "MMS configuration error (carrier config missing)"
            8 -> "No mobile data network available for MMS"
            else -> "MMS error"
        }
        return "$text (code $code)"
    }

    private fun describeSmsError(code: Int, intent: Intent): String {
        val radioCode = intent.getIntExtra("errorCode", -1)
        val base = when (code) {
            SmsManager.RESULT_ERROR_GENERIC_FAILURE -> "Generic radio failure"
            SmsManager.RESULT_ERROR_NO_SERVICE -> "No cellular service"
            SmsManager.RESULT_ERROR_NULL_PDU -> "Null PDU"
            SmsManager.RESULT_ERROR_RADIO_OFF -> "Cellular radio is off (airplane mode)"
            else -> "SMS send failed (code $code)"
        }
        return if (radioCode != -1) "$base (RIL $radioCode)" else base
    }
}
