part of '../main.dart';

class UserProfile {
  const UserProfile({
    required this.name,
    required this.email,
    required this.phone,
    required this.accountNumber,
    required this.kycLevel,
    required this.biometricsEnabled,
    this.token = '',
    this.refreshToken = '',
    this.userId,
  });

  factory UserProfile.sample() {
    return const UserProfile(
      name: 'Amina Wanjiru',
      email: 'your.email@example.com',
      phone: '+254712345678',
      accountNumber: 'NPY84291350',
      kycLevel: 'Email confirmed',
      biometricsEnabled: true,
    );
  }

  factory UserProfile.fromJson(Map<String, dynamic> json) {
    return UserProfile(
      name: (json['name'] ?? 'NylePay User').toString(),
      email: (json['email'] ?? '').toString(),
      phone: (json['phone'] ?? '').toString(),
      accountNumber: (json['accountNumber'] ?? '').toString(),
      kycLevel: (json['kycLevel'] ?? 'Email confirmed').toString(),
      biometricsEnabled: json['biometricsEnabled'] != false,
      token: (json['token'] ?? '').toString(),
      refreshToken: (json['refreshToken'] ?? '').toString(),
      userId: json['userId'] is int ? json['userId'] as int : null,
    );
  }

  final String name;
  final String email;
  final String phone;
  final String accountNumber;
  final String kycLevel;
  final bool biometricsEnabled;
  final String token;
  final String refreshToken;
  final int? userId;

  Map<String, dynamic> toJson() {
    return {
      'name': name,
      'email': email,
      'phone': phone,
      'accountNumber': accountNumber,
      'kycLevel': kycLevel,
      'biometricsEnabled': biometricsEnabled,
      'token': token,
      'refreshToken': refreshToken,
      'userId': userId,
    };
  }

  UserProfile copyWith({
    String? name,
    String? email,
    String? phone,
    String? accountNumber,
    String? kycLevel,
    bool? biometricsEnabled,
    String? token,
    String? refreshToken,
    int? userId,
  }) {
    return UserProfile(
      name: name ?? this.name,
      email: email ?? this.email,
      phone: phone ?? this.phone,
      accountNumber: accountNumber ?? this.accountNumber,
      kycLevel: kycLevel ?? this.kycLevel,
      biometricsEnabled: biometricsEnabled ?? this.biometricsEnabled,
      token: token ?? this.token,
      refreshToken: refreshToken ?? this.refreshToken,
      userId: userId ?? this.userId,
    );
  }

  String get firstName => name.split(' ').first;
  String get maskedAccountNumber {
    final value = accountNumber.trim();
    if (value.isEmpty) return '';
    final visibleLength = value.length < 6 ? value.length : 6;
    final maskLength = value.length - visibleLength;
    return '${value.substring(0, visibleLength)}${List.filled(maskLength, '*').join()}';
  }

  String get initials {
    final parts = name.trim().split(RegExp(r'\s+'));
    if (parts.length == 1) return parts.first.substring(0, 1).toUpperCase();
    return '${parts.first[0]}${parts.last[0]}'.toUpperCase();
  }
}

class MiniApp {
  const MiniApp({
    required this.title,
    required this.subtitle,
    required this.icon,
    required this.color,
    this.assetIcon,
  });

  final String title;
  final String subtitle;
  final IconData icon;
  final Color color;
  final String? assetIcon;
}

class Activity {
  const Activity({
    required this.title,
    required this.subtitle,
    required this.amount,
    required this.icon,
    required this.color,
  });

  final String title;
  final String subtitle;
  final String amount;
  final IconData icon;
  final Color color;
}

class _Action {
  const _Action(this.label, this.icon, this.color);

  final String label;
  final IconData icon;
  final Color color;
}
