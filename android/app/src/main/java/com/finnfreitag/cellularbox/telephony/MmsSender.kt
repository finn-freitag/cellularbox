package com.finnfreitag.cellularbox.telephony

import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.Uri
import androidx.core.content.FileProvider
import com.finnfreitag.cellularbox.GatewayState
import com.finnfreitag.cellularbox.config.Prefs
import android.os.Handler
import android.os.Looper
import android.telephony.TelephonyManager
import com.finnfreitag.cellularbox.service.NetDiag
import java.util.concurrent.ConcurrentHashMap
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.File

object MmsSender {

    /** Android's MMS service gives up on its own after a few minutes; never let a message hang longer. */
    private const val RESULT_TIMEOUT_MS = 10 * 60_000L

    /** Packages that host Android's MMS service and need to read the PDU from our FileProvider. */
    private val MMS_SERVICE_PACKAGES = listOf("com.android.mms.service", "com.android.phone")

    private val handedToServiceAt = ConcurrentHashMap<String, Long>()
    private val mainHandler = Handler(Looper.getMainLooper())

    fun elapsedSinceSend(messageId: String): String {
        val t0 = handedToServiceAt[messageId] ?: return ""
        return "after %.1fs".format(java.util.Locale.US, (System.currentTimeMillis() - t0) / 1000.0)
    }

    /** Called by SmsStatusReceiver when Android reported a result; returns false if the watchdog already did. */
    fun onResult(messageId: String): Boolean {
        handedToServiceAt.remove(messageId)
        return timedOut.remove(messageId) == null
    }

    private val timedOut = ConcurrentHashMap<String, Boolean>()

    @Suppress("DEPRECATION")
    private fun mobileDataOn(context: Context): Boolean = try {
        val tm = context.getSystemService(Context.TELEPHONY_SERVICE) as TelephonyManager
        tm.dataState == TelephonyManager.DATA_CONNECTED || tm.dataState == TelephonyManager.DATA_SUSPENDED
    } catch (_: Exception) {
        true
    }

    data class OutboundAttachmentRef(
        val id: String,
        val filename: String,
        val contentType: String,
        val downloadUrl: String
    )

    fun sendMms(
        context: Context,
        httpClient: OkHttpClient,
        prefs: Prefs,
        messageId: String,
        to: String,
        subject: String,
        body: String,
        attachments: List<OutboundAttachmentRef>,
        onFailure: (String) -> Unit
    ) {
        try {
            val parts = ArrayList<MmsPduCodec.MmsPart>(attachments.size)
            for ((index, att) in attachments.withIndex()) {
                // Only ever fetch media from our own dashboard: the phone token is attached to
                // this request, so absolute or protocol-relative URLs must never be followed.
                val path = att.downloadUrl
                if (!path.startsWith("/api/phone/media/") || path.contains("..") || path.contains("//")) {
                    throw IllegalArgumentException("Refusing unexpected attachment URL")
                }
                val url = prefs.dashboardUrl + path
                val req = Request.Builder()
                    .url(url)
                    .header("Authorization", "Bearer ${prefs.phoneToken}")
                    .get()
                    .build()
                val bytes = httpClient.newCall(req).execute().use { resp ->
                    if (!resp.isSuccessful) {
                        throw IllegalStateException("Failed to download MMS attachment ${att.filename} (HTTP ${resp.code})")
                    }
                    resp.body?.bytes() ?: ByteArray(0)
                }
                parts.add(
                    MmsPduCodec.MmsPart(
                        filename = att.filename.ifBlank { "part_$index.bin" },
                        contentType = att.contentType.ifBlank { "application/octet-stream" },
                        contentId = "att_$index",
                        data = bytes
                    )
                )
            }

            val pduBytes = MmsPduCodec.encodeSendReq(
                transactionId = "cb-$messageId",
                toNumbers = listOf(to),
                subject = subject,
                textBody = body,
                attachments = parts
            )

            val pduDir = File(context.cacheDir, "mms_pdu").apply { mkdirs() }
            val pduFile = File(pduDir, "$messageId.pdu")
            pduFile.writeBytes(pduBytes)

            val contentUri = FileProvider.getUriForFile(
                context,
                "${context.packageName}.mmsprovider",
                pduFile
            )

            val sentIntent = Intent(context, SmsStatusReceiver::class.java).apply {
                action = SmsSender.ACTION_MMS_SENT
                data = Uri.parse("cellularbox://mms_sent/$messageId")
                putExtra("message_id", messageId)
                putExtra("total_parts", maxOf(1, parts.size))
                putExtra("pdu_path", pduFile.absolutePath)
            }
            val sentPi = PendingIntent.getBroadcast(
                context,
                0x60000 + (messageId.hashCode() and 0xFFFF),
                sentIntent,
                SmsSender.mutablePendingFlags()
            )

            // Android's MMS service reads the PDU under its own identity: grant it access explicitly.
            for (pkg in MMS_SERVICE_PACKAGES) {
                try {
                    context.grantUriPermission(pkg, contentUri, Intent.FLAG_GRANT_READ_URI_PERMISSION)
                } catch (_: Exception) {
                }
            }

            val smsManager = SimHelper.getSmsManager(context, prefs.subscriptionId)
            handedToServiceAt[messageId] = System.currentTimeMillis()
            smsManager.sendMultimediaMessage(context, contentUri, null, null, sentPi)
            GatewayState.log(
                "MMS $messageId -> $to (${parts.size} file(s), ${pduBytes.size} B PDU) handed to MMS service " +
                    "[${NetDiag.describeRadio(context)}]"
            )
            if (!mobileDataOn(context)) {
                GatewayState.log(
                    "Warning: mobile data is off. MMS are always sent over the carrier's mobile network (not Wi-Fi); " +
                        "on many Android 6 phones this fails while mobile data is switched off."
                )
            }
            mainHandler.postDelayed({
                if (handedToServiceAt.remove(messageId) != null) {
                    timedOut[messageId] = true
                    val err = "No result from Android's MMS service within ${RESULT_TIMEOUT_MS / 60_000} min" +
                        if (mobileDataOn(context)) "" else " (mobile data is off — MMS needs the mobile network)"
                    GatewayState.log("MMS $messageId failed: $err")
                    try {
                        pduFile.delete()
                    } catch (_: Exception) {
                    }
                    SmsStatusReceiver.enqueueStatus(context, messageId, "failed", err, maxOf(1, parts.size))
                }
            }, RESULT_TIMEOUT_MS)
        } catch (e: Exception) {
            val err = "${e.javaClass.simpleName}: ${e.message ?: "MMS send failed"}"
            handedToServiceAt.remove(messageId)
            GatewayState.log("MMS $messageId failed -> $to: $err")
            onFailure(err)
        }
    }
}
