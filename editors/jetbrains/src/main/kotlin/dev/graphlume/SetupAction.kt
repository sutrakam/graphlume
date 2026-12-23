package dev.graphlume

import com.intellij.notification.NotificationGroupManager
import com.intellij.notification.NotificationType
import com.intellij.openapi.actionSystem.AnAction
import com.intellij.openapi.actionSystem.AnActionEvent

/**
 * Registers the GraphLume MCP server for Junie by running
 * `graphlume setup --client Junie` in the project root. GraphLume owns the
 * config format; this action only calls it.
 *
 * graphlume-setup-args: setup --client Junie --no-index --no-rules
 */
class SetupAction : AnAction() {
    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        val base = project.basePath ?: return
        val cmd = listOf("graphlume", "setup", "--client", "Junie", "--no-index", "--no-rules")
        val ok = try {
            ProcessBuilder(cmd).directory(java.io.File(base)).redirectErrorStream(true).start().waitFor() == 0
        } catch (ex: java.io.IOException) {
            false
        }
        NotificationGroupManager.getInstance().getNotificationGroup("GraphLume")
            .createNotification(
                if (ok) "GraphLume MCP server registered for Junie" else "graphlume setup failed; is graphlume on PATH?",
                if (ok) NotificationType.INFORMATION else NotificationType.ERROR,
            ).notify(project)
    }
}
