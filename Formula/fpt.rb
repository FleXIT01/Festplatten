# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.13.1"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.13.1/fpt-macos-arm64"
      sha256 "21841a3f58aec8a738acc1dcd0ae135664941e11c7eb17cc43b0941163563979"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.13.1/fpt-macos-amd64"
      sha256 "b593c4089f7a6b89bab3d7f163601f303efc38c94b43acb77356a752b9e3970e"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.13.1/fpt-linux-arm64"
      sha256 "5aa69872d55dddf547bb4b00de8019a6203b5583cff90b1722d69d85d73602c9"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.13.1/fpt-linux-amd64"
      sha256 "67cf420f25bbd424b417aacb1eb28dea38071f74dfe9b0c4840e60a14e9d8700"
    end
  end

  def install
    f = Dir["fpt-*"].first
    chmod 0755, f
    bin.install f => "fpt"
    generate_completions_from_executable(bin/"fpt", "completion")
    (man1/"fpt.1").write Utils.safe_popen_read(bin/"fpt", "man")
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/fpt --version")
    assert_match "backup", shell_output("#{bin}/fpt __complete back")
  end
end
