import { Users } from "lucide-react";
import { useI18n } from "../../lib/i18n";
import "./ChatFriendBanner.css";

export function ChatFriendBanner({
  isFriendTopic,
  hostCatName,
}: {
  isFriendTopic: boolean;
  hostCatName?: string;
}) {
  const { L } = useI18n();
  if (!isFriendTopic) return null;

  const cleanName = hostCatName?.trim();

  return (
    <div className="friend-topic-banner" role="note">
      <Users size={13} className="friend-topic-banner-icon" />
      <span className="friend-topic-banner-text">
        {cleanName
          ? L(
              `由本机接待猫「${cleanName}」代为联系对方猫 · 发送消息后会先由本机猫转达`,
              `Relayed by your local host cat "${cleanName}" · messages sent here are forwarded to your friend's cat via your local cat`,
            )
          : L(
              "由本机接待猫代为联系对方猫 · 发送消息后会先由本机猫转达",
              "Relayed by your local host cat · messages sent here are forwarded to your friend's cat via your local cat",
            )}
      </span>
    </div>
  );
}
