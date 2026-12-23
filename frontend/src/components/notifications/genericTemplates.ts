/**
 * Starter texts for the generic JSON providers (webhook, Discord, Slack and the like). Every inserted
 * value goes through `toJSON`, so a message with quotes, a backslash or a line break stays valid JSON.
 * `detailed` matches the backend's `legacyDetailedTemplate`, which reads host details from `.Data`.
 * Template variables are the ones a send provides: `.Title`, `.Message`, `.Time`, `.EventType`, `.Data`.
 */
export const GENERIC_TEMPLATE_PRESETS = {
  minimal: '{"message": {{toJSON .Message}}, "title": {{toJSON .Title}}, "time": {{toJSON .Time}}, "event": {{toJSON .EventType}}}',
  detailed:
    '{"title": {{toJSON .Title}}, "message": {{toJSON .Message}}, "time": {{toJSON .Time}}, "event": {{toJSON .EventType}}, "host": {{toJSON (index .Data "HostName")}}, "host_ip": {{toJSON (index .Data "HostIP")}}, "service_count": {{toJSON (index .Data "ServiceCount")}}, "services": {{toJSON (index .Data "Services")}}, "data": {{toJSON .Data}}}',
} as const;
