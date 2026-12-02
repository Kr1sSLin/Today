package dev.mygo

import android.Manifest
import android.app.AlarmManager
import android.os.Build
import org.json.JSONArray
import org.json.JSONObject

/** Android plugin bridge for exact alarms and notification permissions. */
class TodayBridgePlugin : MyGoPlugin {
    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        when (method) {
            "ping" -> {
                val am = PluginHost.context.getSystemService(AlarmManager::class.java)
                val canExact = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                    am?.canScheduleExactAlarms() == true
                } else {
                    true
                }
                reply.success(
                    mapOf(
                        "platform" to "android",
                        "sdkInt" to Build.VERSION.SDK_INT,
                        "canExactAlarm" to canExact,
                    ),
                )
            }
            "requestNotificationPermission" -> {
                if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) {
                    reply.success(mapOf("granted" to true))
                    return
                }
                PluginHost.requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS)) { granted ->
                    reply.success(mapOf("granted" to granted))
                }
            }
            "syncAlarms" -> {
                val enabled = args.optBoolean("enabled", true)
                val reminders = args.optJSONArray("reminders") ?: JSONArray()
                TodayAlarmStore.syncAlarms(PluginHost.context, enabled, reminders)
                reply.success(null)
            }
            "notifyNow" -> {
                val id = args.optString("id")
                val title = args.optString("title")
                val body = args.optString("body")
                TodayAlarmStore.showNotification(PluginHost.context, id, title, body)
                reply.success(null)
            }
            else -> reply.failure(PluginFailure("UnknownMethod", method))
        }
    }
}
