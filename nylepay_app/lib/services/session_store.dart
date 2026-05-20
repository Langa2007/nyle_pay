part of '../main.dart';

class SessionStore {
  static const _profileKey = 'nylepay.profile';
  static const _pinKey = 'nylepay.pin';
  static const _biometricsKey = 'nylepay.biometrics';
  static const _lastSeenKey = 'nylepay.lastSeen';
  static const _maxIdleDays = 14;

  Future<SavedSession?> load() async {
    final prefs = await SharedPreferences.getInstance();
    final rawProfile = prefs.getString(_profileKey);
    final pin = prefs.getString(_pinKey);
    if (rawProfile == null || pin == null || pin.length != 4) return null;

    final lastSeen = DateTime.tryParse(prefs.getString(_lastSeenKey) ?? '');
    if (lastSeen == null ||
        DateTime.now().difference(lastSeen).inDays >= _maxIdleDays) {
      return null;
    }

    final profileJson = jsonDecode(rawProfile) as Map<String, dynamic>;
    return SavedSession(
      profile: UserProfile.fromJson(profileJson),
      pin: pin,
      biometricsEnabled: prefs.getBool(_biometricsKey) ?? true,
    );
  }

  Future<SavedSession?> loadForEmail(String email) async {
    final session = await load();
    if (session == null) return null;
    if (session.profile.email.trim().toLowerCase() !=
        email.trim().toLowerCase()) {
      return null;
    }
    return session;
  }

  Future<void> save({
    required UserProfile profile,
    required String pin,
    required bool biometricsEnabled,
  }) async {
    final prefs = await SharedPreferences.getInstance();
    await prefs.setString(_profileKey, jsonEncode(profile.toJson()));
    await prefs.setString(_pinKey, pin);
    await prefs.setBool(_biometricsKey, biometricsEnabled);
    await touch();
  }

  Future<void> touch() async {
    final prefs = await SharedPreferences.getInstance();
    await prefs.setString(_lastSeenKey, DateTime.now().toIso8601String());
  }

  Future<void> clear() async {
    final prefs = await SharedPreferences.getInstance();
    await prefs.remove(_profileKey);
    await prefs.remove(_pinKey);
    await prefs.remove(_biometricsKey);
    await prefs.remove(_lastSeenKey);
  }
}

class SavedSession {
  const SavedSession({
    required this.profile,
    required this.pin,
    required this.biometricsEnabled,
  });

  final UserProfile profile;
  final String pin;
  final bool biometricsEnabled;
}
