#!/usr/bin/env bash
# Shared by the Appium qualification matrix and the native instrumentation job.
set -euo pipefail

export JAVA_HOME="$JAVA_HOME_21_X64"
echo "JAVA_HOME=$JAVA_HOME" >> "$GITHUB_ENV"

echo 'KERNEL=="kvm", GROUP="kvm", MODE="0666", OPTIONS+="static_node=kvm"' | sudo tee /etc/udev/rules.d/99-kvm.rules
sudo udevadm control --reload-rules
sudo udevadm trigger --name-match=kvm

tools="$ANDROID_HOME/cmdline-tools/latest/bin"
image="system-images;android-35;google_apis;x86_64"
# yes exits on SIGPIPE once sdkmanager has read all its answers.
{ yes || true; } | "$tools/sdkmanager" --licenses > /dev/null
"$tools/sdkmanager" platform-tools emulator "platforms;android-35" "build-tools;35.0.0" "$image" > /dev/null

# Match the minimal environment used by the SDK when starting the emulator.
mkdir -p "$HOME/.android/avd"
ANDROID_AVD_HOME="$HOME/.android/avd" "$tools/avdmanager" create avd -n "$NINELIVES_ANDROID_AVD" -k "$image" -d pixel_6 <<<no
env -i PATH="$PATH" HOME="$HOME" ANDROID_HOME="$ANDROID_HOME" "$ANDROID_HOME/emulator/emulator" -list-avds | grep -Fx "$NINELIVES_ANDROID_AVD"
"$ANDROID_HOME/emulator/emulator" -accel-check
