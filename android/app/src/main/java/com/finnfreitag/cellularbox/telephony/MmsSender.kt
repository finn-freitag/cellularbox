package com.finnfreitag.cellularbox.telephony

import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.Uri
import androidx.core.content.FileProvider
import com.finnfreitag.cellularbox.GatewayState
import com.finnfreitag.cellularbox.config.Prefs
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.File

object MmsSender {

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

            val smsManager = SimHelper.getSmsManager(context, prefs.subscriptionId)
            smsManager.sendMultimediaMessage(context, contentUri, null, null, sentPi)
            GatewayState.log("MMS -> $to (${parts.size} file(s), ${pduBytes.size} B PDU)")
        } catch (e: Exception) {
            val err = "${e.javaClass.simpleName}: ${e.message ?: "MMS send failed"}"
            GatewayState.log("MMS failed -> $to: $err")
            onFailure(err)
        }
    }
}
