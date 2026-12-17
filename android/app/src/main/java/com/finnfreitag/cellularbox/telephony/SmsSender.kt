package com.finnfreitag.cellularbox.telephony

import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import com.finnfreitag.cellularbox.GatewayState
import com.finnfreitag.cellularbox.config.Prefs
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

object SmsSender {
    const val ACTION_SMS_SENT = "com.finnfreitag.cellularbox.SMS_SENT"
    const val ACTION_SMS_DELIVERED = "com.finnfreitag.cellularbox.SMS_DELIVERED"
    const val ACTION_MMS_SENT = "com.finnfreitag.cellularbox.MMS_SENT"

    private class MultipartTracker(val totalParts: Int) {
        val okParts = AtomicInteger(0)
        val failed = AtomicBoolean(false)
    }

    private val trackers = ConcurrentHashMap<String, MultipartTracker>()

    /** When each message was handed to the radio, to log how long the radio took to report back. */
    private val handedToRadioAt = ConcurrentHashMap<String, Long>()

    /** "after 1.2s" since the message was handed to the radio, or "" if unknown (app restarted). */
    fun elapsedSinceSend(messageId: String): String {
        val t0 = handedToRadioAt[messageId] ?: return ""
        val ms = System.currentTimeMillis() - t0
        return "after %.1fs".format(java.util.Locale.US, ms / 1000.0)
    }

    fun forgetSendTime(messageId: String) {
        handedToRadioAt.remove(messageId)
    }

    fun mutablePendingFlags(): Int {
        var flags = PendingIntent.FLAG_UPDATE_CURRENT
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            flags = flags or PendingIntent.FLAG_MUTABLE
        }
        return flags
    }

    fun sendSms(
        context: Context,
        prefs: Prefs,
        messageId: String,
        to: String,
        body: String,
        onImmediateFailure: (String) -> Unit
    ) {
        try {
            val smsManager = SimHelper.getSmsManager(context, prefs.subscriptionId)
            val parts = smsManager.divideMessage(body)
            val count = maxOf(1, parts.size)
            trackers[messageId] = MultipartTracker(count)

            val sentIntents = ArrayList<PendingIntent>(count)
            val deliveredIntents = ArrayList<PendingIntent>(count)

            for (i in 0 until count) {
                val sentIntent = Intent(context, SmsStatusReceiver::class.java).apply {
                    action = ACTION_SMS_SENT
                    data = Uri.parse("cellularbox://sms_sent/$messageId/$i")
                    putExtra("message_id", messageId)
                    putExtra("total_parts", count)
                }
                val delivIntent = Intent(context, SmsStatusReceiver::class.java).apply {
                    action = ACTION_SMS_DELIVERED
                    data = Uri.parse("cellularbox://sms_deliv/$messageId/$i")
                    putExtra("message_id", messageId)
                    putExtra("total_parts", count)
                }
                sentIntents.add(
                    PendingIntent.getBroadcast(
                        context,
                        (messageId.hashCode() and 0x7FFF) * 16 + i,
                        sentIntent,
                        mutablePendingFlags()
                    )
                )
                deliveredIntents.add(
                    PendingIntent.getBroadcast(
                        context,
                        0x40000 + (messageId.hashCode() and 0x7FFF) * 16 + i,
                        delivIntent,
                        mutablePendingFlags()
                    )
                )
            }

            handedToRadioAt[messageId] = System.currentTimeMillis()
            if (handedToRadioAt.size > 200) handedToRadioAt.keys.firstOrNull()?.let { handedToRadioAt.remove(it) }
            if (count == 1) {
                smsManager.sendTextMessage(to, null, body, sentIntents[0], deliveredIntents[0])
            } else {
                smsManager.sendMultipartTextMessage(to, null, parts, sentIntents, deliveredIntents)
            }
            GatewayState.log(
                "SMS $messageId -> $to ($count part(s)) handed to radio " +
                    "[${com.finnfreitag.cellularbox.service.NetDiag.describeRadio(context)}]"
            )
        } catch (e: Exception) {
            trackers.remove(messageId)
            val msg = "${e.javaClass.simpleName}: ${e.message ?: "send failed"}"
            GatewayState.log("SMS failed -> $to: $msg")
            onImmediateFailure(msg)
        }
    }

    fun onPartSent(messageId: String, totalParts: Int, ok: Boolean, errorDesc: String): Pair<String, String>? {
        val tracker = trackers.getOrPut(messageId) { MultipartTracker(maxOf(1, totalParts)) }
        if (!ok) {
            if (tracker.failed.compareAndSet(false, true)) {
                trackers.remove(messageId)
                return "failed" to errorDesc
            }
            return null
        }
        val done = tracker.okParts.incrementAndGet()
        if (done >= tracker.totalParts && !tracker.failed.get()) {
            trackers.remove(messageId)
            return "sent" to ""
        }
        return null
    }
}
