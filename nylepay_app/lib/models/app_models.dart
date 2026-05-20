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
      'userId': userId,
    };
  }

  String get firstName => name.split(' ').first;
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
  });

  final String title;
  final String subtitle;
  final IconData icon;
  final Color color;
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
