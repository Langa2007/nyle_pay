import 'dart:convert';

import 'package:device_preview/device_preview.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:http/http.dart' as http;

void main() {
  runApp(
    DevicePreview(
      enabled: !kReleaseMode,
      builder: (context) => const NylePayApp(),
    ),
  );
}

class NylePayApp extends StatelessWidget {
  const NylePayApp({super.key});

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'NylePay',
      debugShowCheckedModeBanner: false,
      locale: DevicePreview.locale(context),
      builder: DevicePreview.appBuilder,
      theme: ThemeData(
        useMaterial3: true,
        scaffoldBackgroundColor: NyleColors.canvas,
        colorScheme: ColorScheme.fromSeed(
          seedColor: NyleColors.blue,
          primary: NyleColors.blue,
          secondary: NyleColors.teal,
          surface: Colors.white,
        ),
        fontFamily: 'Roboto',
        appBarTheme: const AppBarTheme(
          backgroundColor: Colors.white,
          foregroundColor: NyleColors.ink,
          elevation: 0,
          centerTitle: false,
        ),
        bottomNavigationBarTheme: const BottomNavigationBarThemeData(
          selectedItemColor: NyleColors.blue,
          unselectedItemColor: NyleColors.muted,
          backgroundColor: Colors.white,
          type: BottomNavigationBarType.fixed,
          elevation: 12,
        ),
      ),
      home: const NylePayShell(),
    );
  }
}

class NylePayShell extends StatefulWidget {
  const NylePayShell({super.key});

  @override
  State<NylePayShell> createState() => _NylePayShellState();
}

class _NylePayShellState extends State<NylePayShell> {
  AppStage _stage = AppStage.onboarding;
  int _tab = 0;
  String _pin = '';
  bool _biometricsEnabled = true;
  UserProfile _profile = UserProfile.sample();

  void _completeOnboarding(UserProfile profile, String pin, bool biometrics) {
    setState(() {
      _profile = profile;
      _pin = pin;
      _biometricsEnabled = biometrics;
      _stage = AppStage.app;
    });
  }

  void _lock() {
    setState(() => _stage = AppStage.passcode);
  }

  void _unlock() {
    setState(() => _stage = AppStage.app);
  }

  @override
  Widget build(BuildContext context) {
    return switch (_stage) {
      AppStage.onboarding => OnboardingFlow(onComplete: _completeOnboarding),
      AppStage.passcode => PasscodeScreen(
        pin: _pin,
        biometricsEnabled: _biometricsEnabled,
        onUnlock: _unlock,
      ),
      AppStage.app => MainScaffold(
        profile: _profile,
        currentTab: _tab,
        onTabChanged: (index) => setState(() => _tab = index),
        onLock: _lock,
      ),
    };
  }
}

enum AppStage { onboarding, passcode, app }

class OnboardingFlow extends StatefulWidget {
  const OnboardingFlow({super.key, required this.onComplete});

  final void Function(UserProfile profile, String pin, bool biometrics)
  onComplete;

  @override
  State<OnboardingFlow> createState() => _OnboardingFlowState();
}

class _OnboardingFlowState extends State<OnboardingFlow> {
  final _api = NyleApiClient();
  bool _loginMode = false;
  int _step = 0;
  bool _emailVerified = false;
  bool _biometrics = true;
  bool _busy = false;
  ApiSession? _pendingSession;

  final _nameController = TextEditingController();
  final _phoneController = TextEditingController();
  final _emailController = TextEditingController();
  final _passwordController = TextEditingController();
  final _confirmPasswordController = TextEditingController();
  final _emailCodeController = TextEditingController();
  final _pinController = TextEditingController();
  final _confirmPinController = TextEditingController();

  @override
  void dispose() {
    _nameController.dispose();
    _phoneController.dispose();
    _emailController.dispose();
    _passwordController.dispose();
    _confirmPasswordController.dispose();
    _emailCodeController.dispose();
    _pinController.dispose();
    _confirmPinController.dispose();
    super.dispose();
  }

  Future<void> _requestEmailCode() async {
    final email = _emailController.text.trim();
    final password = _passwordController.text;
    final name = _nameController.text.trim();

    if (email.isEmpty || password.isEmpty) {
      _showMessage('Enter your email and password.');
      return;
    }
    if (!_loginMode) {
      if (name.isEmpty) {
        _showMessage('Enter your full name.');
        return;
      }
      if (password.length < 8 ||
          !_hasUpperLowerNumberSymbol(password) ||
          password.toLowerCase().contains(
            name.split(RegExp(r'\s+')).first.toLowerCase(),
          )) {
        _showMessage(
          'Use 8+ characters with uppercase, lowercase, number, symbol, and not your first name.',
        );
        return;
      }
      if (password != _confirmPasswordController.text) {
        _showMessage('Passwords do not match.');
        return;
      }
    }

    await _runApiCall(() async {
      await _api.requestEmailCode(
        fullName: name,
        email: email,
        password: password,
        signup: !_loginMode,
      );
      setState(() {
        _emailVerified = false;
        _step = 1;
      });
      _showMessage('Email code sent.');
    });
  }

  Future<void> _confirmEmailCode() async {
    final email = _emailController.text.trim();
    final code = _emailCodeController.text.trim();
    if (code.length != 6) {
      _showMessage('Enter the 6 digit email code.');
      return;
    }

    await _runApiCall(() async {
      final session = await _api.confirmEmailCode(email: email, code: code);
      setState(() {
        _pendingSession = session;
        _emailVerified = true;
        _step = 2;
      });
      _showMessage('Email confirmed.');
    });
  }

  Future<void> _runApiCall(Future<void> Function() action) async {
    setState(() => _busy = true);
    try {
      await action();
    } on NyleApiException catch (error) {
      _showMessage(error.message);
    } catch (_) {
      _showMessage('Could not connect. Please try again.');
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  bool _hasUpperLowerNumberSymbol(String password) {
    return RegExp('[A-Z]').hasMatch(password) &&
        RegExp('[a-z]').hasMatch(password) &&
        RegExp(r'\d').hasMatch(password) &&
        RegExp(r'[^A-Za-z0-9]').hasMatch(password);
  }

  UserProfile _profileFromFields(String kycLevel) {
    final name = _nameController.text.trim().isEmpty
        ? (_pendingSession?.fullName ?? 'NylePay User')
        : _nameController.text.trim();
    final email = _emailController.text.trim().isEmpty
        ? (_pendingSession?.email ?? 'user@nylepay.co.ke')
        : _emailController.text.trim();
    final phone = _phoneController.text.trim().isEmpty
        ? '+254700000000'
        : _phoneController.text.trim();
    return UserProfile(
      name: name,
      email: email,
      phone: phone,
      accountNumber: _pendingSession?.accountNumber.isNotEmpty == true
          ? _pendingSession!.accountNumber
          : 'NPY84291350',
      kycLevel: kycLevel,
      biometricsEnabled: _biometrics,
      token: _pendingSession?.token ?? '',
      userId: _pendingSession?.userId,
    );
  }

  void _next() {
    if (_busy) return;
    if (_step == 0) {
      _requestEmailCode();
      return;
    }
    if (_step == 1) {
      _confirmEmailCode();
      return;
    }
    if (_step == 2) {
      final pin = _pinController.text.trim();
      final confirmPin = _confirmPinController.text.trim();
      if (pin.length != 4 || confirmPin.length != 4 || pin != confirmPin) {
        _showMessage('Enter matching 4 digit PINs.');
        return;
      }
      widget.onComplete(
        _profileFromFields('Email confirmed'),
        pin,
        _biometrics,
      );
      return;
    }
  }

  void _showMessage(String message) {
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(content: Text(message), behavior: SnackBarBehavior.floating),
    );
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      body: SafeArea(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(20),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const SizedBox(height: 20),
              const BrandLockup(),
              const SizedBox(height: 28),
              AuthModeSwitch(
                loginMode: _loginMode,
                onChanged: (loginMode) {
                  setState(() {
                    _loginMode = loginMode;
                    _step = 0;
                  });
                },
              ),
              const SizedBox(height: 22),
              Text(
                _stepTitle,
                style: const TextStyle(
                  color: NyleColors.ink,
                  fontSize: 34,
                  fontWeight: FontWeight.w800,
                  height: 1.05,
                ),
              ),
              const SizedBox(height: 10),
              Text(
                _stepCopy,
                style: const TextStyle(
                  color: NyleColors.slate,
                  fontSize: 16,
                  height: 1.5,
                ),
              ),
              const SizedBox(height: 24),
              StepDots(current: _step, total: 3),
              const SizedBox(height: 24),
              AnimatedSwitcher(
                duration: const Duration(milliseconds: 220),
                child: switch (_step) {
                  0 =>
                    _loginMode
                        ? _LoginStep(
                            key: const ValueKey('login'),
                            emailController: _emailController,
                            passwordController: _passwordController,
                          )
                        : _IdentityStep(
                            key: const ValueKey('identity'),
                            nameController: _nameController,
                            phoneController: _phoneController,
                            emailController: _emailController,
                            passwordController: _passwordController,
                            confirmPasswordController:
                                _confirmPasswordController,
                          ),
                  1 => _VerificationStep(
                    key: const ValueKey('verification'),
                    emailCodeController: _emailCodeController,
                    emailVerified: _emailVerified,
                  ),
                  _ => _PinStep(
                    key: const ValueKey('pin'),
                    pinController: _pinController,
                    confirmPinController: _confirmPinController,
                    biometrics: _biometrics,
                    onBiometricsChanged: (value) {
                      setState(() => _biometrics = value);
                    },
                    onUseDemoPin: () {
                      _pinController.text = '1234';
                      _confirmPinController.text = '1234';
                    },
                  ),
                },
              ),
              const SizedBox(height: 24),
              SizedBox(
                width: double.infinity,
                child: FilledButton(
                  onPressed: _busy ? null : _next,
                  style: FilledButton.styleFrom(
                    minimumSize: const Size.fromHeight(56),
                    shape: RoundedRectangleBorder(
                      borderRadius: BorderRadius.circular(10),
                    ),
                    backgroundColor: NyleColors.blue,
                  ),
                  child: Text(
                    _busy
                        ? 'Please wait...'
                        : _step == 0
                        ? (_loginMode
                              ? 'Login and send code'
                              : 'Send email code')
                        : _step == 1
                        ? 'Confirm email'
                        : 'Complete setup',
                  ),
                ),
              ),
              if (_step > 0)
                TextButton(
                  onPressed: () => setState(() => _step -= 1),
                  child: const Text('Back'),
                ),
            ],
          ),
        ),
      ),
    );
  }

  String get _stepTitle {
    if (_loginMode && _step == 0) return 'Login to your account.';
    return switch (_step) {
      0 => 'Create your NylePay access.',
      1 => 'Confirm your email.',
      _ => 'Set your 4 digit login PIN.',
    };
  }

  String get _stepCopy {
    if (_loginMode && _step == 0) {
      return 'Use your email and password. We will send a code before opening your account.';
    }
    return switch (_step) {
      0 =>
        'This app is for users moving money between M-Pesa, Airtel Money, banks, wallet, Paybill, Till, Pochi, and supported crypto balances.',
      1 => 'Enter the code sent to your email address.',
      _ =>
        'Your PIN becomes the daily login code. Fingerprint login can be enabled on supported devices.',
    };
  }
}

class AuthModeSwitch extends StatelessWidget {
  const AuthModeSwitch({
    super.key,
    required this.loginMode,
    required this.onChanged,
  });

  final bool loginMode;
  final ValueChanged<bool> onChanged;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.all(4),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: NyleColors.border),
      ),
      child: Row(
        children: [
          Expanded(
            child: _ModeButton(
              label: 'Register',
              selected: !loginMode,
              onTap: () => onChanged(false),
            ),
          ),
          Expanded(
            child: _ModeButton(
              label: 'Login',
              selected: loginMode,
              onTap: () => onChanged(true),
            ),
          ),
        ],
      ),
    );
  }
}

class _ModeButton extends StatelessWidget {
  const _ModeButton({
    required this.label,
    required this.selected,
    required this.onTap,
  });

  final String label;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return InkWell(
      borderRadius: BorderRadius.circular(8),
      onTap: onTap,
      child: AnimatedContainer(
        duration: const Duration(milliseconds: 160),
        height: 42,
        alignment: Alignment.center,
        decoration: BoxDecoration(
          color: selected ? NyleColors.blue : Colors.transparent,
          borderRadius: BorderRadius.circular(8),
        ),
        child: Text(
          label,
          style: TextStyle(
            color: selected ? Colors.white : NyleColors.slate,
            fontWeight: FontWeight.w900,
          ),
        ),
      ),
    );
  }
}

class _IdentityStep extends StatelessWidget {
  const _IdentityStep({
    super.key,
    required this.nameController,
    required this.phoneController,
    required this.emailController,
    required this.passwordController,
    required this.confirmPasswordController,
  });

  final TextEditingController nameController;
  final TextEditingController phoneController;
  final TextEditingController emailController;
  final TextEditingController passwordController;
  final TextEditingController confirmPasswordController;

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        children: [
          NyleTextField(
            controller: nameController,
            label: 'Full name',
            icon: Icons.person_outline,
          ),
          const SizedBox(height: 14),
          NyleTextField(
            controller: phoneController,
            label: 'Phone number',
            icon: Icons.phone_iphone,
            keyboardType: TextInputType.phone,
          ),
          const SizedBox(height: 14),
          NyleTextField(
            controller: emailController,
            label: 'Email address',
            icon: Icons.mail_outline,
            keyboardType: TextInputType.emailAddress,
          ),
          const SizedBox(height: 14),
          NyleTextField(
            controller: passwordController,
            label: 'Password',
            icon: Icons.lock_outline,
            obscureText: true,
          ),
          const SizedBox(height: 14),
          NyleTextField(
            controller: confirmPasswordController,
            label: 'Confirm password',
            icon: Icons.lock_reset_outlined,
            obscureText: true,
          ),
        ],
      ),
    );
  }
}

class _LoginStep extends StatelessWidget {
  const _LoginStep({
    super.key,
    required this.emailController,
    required this.passwordController,
  });

  final TextEditingController emailController;
  final TextEditingController passwordController;

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          NyleTextField(
            controller: emailController,
            label: 'Email address',
            icon: Icons.mail_outline,
            keyboardType: TextInputType.emailAddress,
          ),
          const SizedBox(height: 14),
          NyleTextField(
            controller: passwordController,
            label: 'Password',
            icon: Icons.lock_outline,
            obscureText: true,
          ),
        ],
      ),
    );
  }
}

class _VerificationStep extends StatelessWidget {
  const _VerificationStep({
    super.key,
    required this.emailCodeController,
    required this.emailVerified,
  });

  final TextEditingController emailCodeController;
  final bool emailVerified;

  @override
  Widget build(BuildContext context) {
    return Column(
      children: [
        VerifyCard(
          title: 'Email verification',
          subtitle: 'Enter the code sent to your inbox.',
          controller: emailCodeController,
          verified: emailVerified,
          icon: Icons.mark_email_read_outlined,
        ),
      ],
    );
  }
}

class _PinStep extends StatelessWidget {
  const _PinStep({
    super.key,
    required this.pinController,
    required this.confirmPinController,
    required this.biometrics,
    required this.onBiometricsChanged,
    required this.onUseDemoPin,
  });

  final TextEditingController pinController;
  final TextEditingController confirmPinController;
  final bool biometrics;
  final ValueChanged<bool> onBiometricsChanged;
  final VoidCallback onUseDemoPin;

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        children: [
          NyleTextField(
            controller: pinController,
            label: '4 digit PIN',
            icon: Icons.pin_outlined,
            obscureText: true,
            maxLength: 4,
            keyboardType: TextInputType.number,
          ),
          const SizedBox(height: 14),
          NyleTextField(
            controller: confirmPinController,
            label: 'Confirm PIN',
            icon: Icons.lock_outline,
            obscureText: true,
            maxLength: 4,
            keyboardType: TextInputType.number,
          ),
          const SizedBox(height: 16),
          Container(
            padding: const EdgeInsets.all(14),
            decoration: BoxDecoration(
              color: NyleColors.blueSoft,
              borderRadius: BorderRadius.circular(10),
              border: Border.all(color: NyleColors.blueBorder),
            ),
            child: SwitchListTile(
              value: biometrics,
              onChanged: onBiometricsChanged,
              dense: true,
              contentPadding: EdgeInsets.zero,
              secondary: const Icon(Icons.fingerprint, color: NyleColors.blue),
              title: const Text(
                'Use fingerprint login',
                style: TextStyle(fontWeight: FontWeight.w700),
              ),
              subtitle: const Text('Mocked for now, ready for native wiring.'),
            ),
          ),
          const SizedBox(height: 12),
          SizedBox(
            width: double.infinity,
            child: OutlinedButton.icon(
              onPressed: onUseDemoPin,
              icon: const Icon(Icons.pin_outlined),
              label: const Text('Use demo PIN 1234'),
            ),
          ),
        ],
      ),
    );
  }
}

class PasscodeScreen extends StatefulWidget {
  const PasscodeScreen({
    super.key,
    required this.pin,
    required this.biometricsEnabled,
    required this.onUnlock,
  });

  final String pin;
  final bool biometricsEnabled;
  final VoidCallback onUnlock;

  @override
  State<PasscodeScreen> createState() => _PasscodeScreenState();
}

class _PasscodeScreenState extends State<PasscodeScreen> {
  String _input = '';

  void _tap(String value) {
    if (_input.length == 4) return;
    setState(() => _input += value);
    if (_input.length == 4) {
      Future<void>.delayed(const Duration(milliseconds: 120), () {
        if (!mounted) return;
        if (_input == widget.pin) {
          widget.onUnlock();
        } else {
          ScaffoldMessenger.of(context).showSnackBar(
            const SnackBar(
              content: Text('Wrong PIN. Try again.'),
              behavior: SnackBarBehavior.floating,
            ),
          );
          setState(() => _input = '');
        }
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      body: SafeArea(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Column(
            children: [
              const Spacer(),
              const BrandLockup(centered: true),
              const SizedBox(height: 34),
              const Text(
                'Enter your PIN',
                style: TextStyle(fontSize: 28, fontWeight: FontWeight.w800),
              ),
              const SizedBox(height: 8),
              const Text(
                'Use your 4 digit NylePay PIN to continue.',
                style: TextStyle(color: NyleColors.slate),
              ),
              const SizedBox(height: 28),
              PinDots(length: _input.length),
              const SizedBox(height: 28),
              NumberPad(
                onTap: _tap,
                onDelete: () {
                  if (_input.isNotEmpty) {
                    setState(
                      () => _input = _input.substring(0, _input.length - 1),
                    );
                  }
                },
                onBiometric: widget.biometricsEnabled ? widget.onUnlock : null,
              ),
              const Spacer(),
            ],
          ),
        ),
      ),
    );
  }
}

class MainScaffold extends StatelessWidget {
  const MainScaffold({
    super.key,
    required this.profile,
    required this.currentTab,
    required this.onTabChanged,
    required this.onLock,
  });

  final UserProfile profile;
  final int currentTab;
  final ValueChanged<int> onTabChanged;
  final VoidCallback onLock;

  @override
  Widget build(BuildContext context) {
    final page = currentTab == 0
        ? HomeScreen(profile: profile)
        : ProfileScreen(profile: profile, onLock: onLock);

    return Scaffold(
      drawer: AppSidebar(profile: profile, onLock: onLock),
      appBar: AppBar(
        titleSpacing: 0,
        title: const BrandLockup(compact: true),
        actions: [
          IconButton(
            tooltip: 'Lock',
            onPressed: onLock,
            icon: const Icon(Icons.lock_outline),
          ),
          const SizedBox(width: 8),
        ],
      ),
      body: page,
      bottomNavigationBar: BottomNavigationBar(
        currentIndex: currentTab,
        onTap: onTabChanged,
        items: const [
          BottomNavigationBarItem(
            icon: Icon(Icons.home_outlined),
            activeIcon: Icon(Icons.home),
            label: 'Home',
          ),
          BottomNavigationBarItem(
            icon: Icon(Icons.person_outline),
            activeIcon: Icon(Icons.person),
            label: 'Profile',
          ),
        ],
      ),
    );
  }
}

class HomeScreen extends StatelessWidget {
  const HomeScreen({super.key, required this.profile});

  final UserProfile profile;

  @override
  Widget build(BuildContext context) {
    return ListView(
      padding: const EdgeInsets.fromLTRB(18, 8, 18, 24),
      children: [
        Text(
          'Hi ${profile.firstName}',
          style: const TextStyle(fontSize: 24, fontWeight: FontWeight.w800),
        ),
        const SizedBox(height: 4),
        const Text(
          'Move money between M-Pesa, Airtel Money, banks, and your wallet.',
          style: TextStyle(color: NyleColors.slate),
        ),
        const SizedBox(height: 18),
        BalanceCard(profile: profile),
        const SizedBox(height: 16),
        const QuickActions(),
        const SizedBox(height: 18),
        const SectionTitle(title: 'Mini apps', action: 'All in menu'),
        const SizedBox(height: 10),
        MiniAppGrid(apps: miniApps.take(6).toList()),
        const SizedBox(height: 18),
        const SectionTitle(title: 'Transfer in progress', action: 'Track'),
        const SizedBox(height: 10),
        const RouteStatusCard(),
        const SizedBox(height: 18),
        const SectionTitle(title: 'Recent activity', action: 'View all'),
        const SizedBox(height: 10),
        ...sampleActivities.map((activity) => ActivityTile(activity: activity)),
      ],
    );
  }
}

class BalanceCard extends StatelessWidget {
  const BalanceCard({super.key, required this.profile});

  final UserProfile profile;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.all(18),
      decoration: BoxDecoration(
        color: NyleColors.ink,
        borderRadius: BorderRadius.circular(14),
        boxShadow: const [
          BoxShadow(
            color: Color(0x1F0F172A),
            blurRadius: 26,
            offset: Offset(0, 16),
          ),
        ],
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              const Text(
                'Available balance',
                style: TextStyle(color: Colors.white70, fontSize: 13),
              ),
              const Spacer(),
              StatusPill(
                label: 'Verified',
                icon: Icons.verified_user_outlined,
                color: NyleColors.teal,
                foreground: Colors.white,
              ),
            ],
          ),
          const SizedBox(height: 12),
          const Text(
            'KES 42,850.00',
            style: TextStyle(
              color: Colors.white,
              fontSize: 34,
              fontWeight: FontWeight.w900,
              letterSpacing: -0.4,
            ),
          ),
          const SizedBox(height: 18),
          Row(
            children: [
              Expanded(
                child: _BalanceMeta(
                  label: 'NylePay account',
                  value: profile.accountNumber,
                ),
              ),
              const SizedBox(width: 12),
              const Expanded(
                child: _BalanceMeta(label: 'USD wallet', value: '\$118.20'),
              ),
            ],
          ),
        ],
      ),
    );
  }
}

class _BalanceMeta extends StatelessWidget {
  const _BalanceMeta({required this.label, required this.value});

  final String label;
  final String value;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: Colors.white.withValues(alpha: 0.08),
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: Colors.white.withValues(alpha: 0.10)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            label,
            style: const TextStyle(color: Colors.white60, fontSize: 11),
          ),
          const SizedBox(height: 5),
          Text(
            value,
            style: const TextStyle(
              color: Colors.white,
              fontWeight: FontWeight.w800,
              fontSize: 14,
            ),
          ),
        ],
      ),
    );
  }
}

class QuickActions extends StatelessWidget {
  const QuickActions({super.key});

  @override
  Widget build(BuildContext context) {
    final actions = [
      _Action('Top up', Icons.add_card_outlined, const Color(0xFF2563EB)),
      _Action('Send', Icons.near_me_outlined, const Color(0xFF0D9488)),
      _Action('Pay', Icons.storefront_outlined, const Color(0xFFD97706)),
      _Action(
        'Withdraw',
        Icons.account_balance_outlined,
        const Color(0xFF7C3AED),
      ),
    ];
    return Row(
      children: actions
          .map(
            (action) => Expanded(
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: 4),
                child: InkWell(
                  borderRadius: BorderRadius.circular(12),
                  onTap: () => _openMiniApp(context, action.label),
                  child: Container(
                    height: 86,
                    padding: const EdgeInsets.all(10),
                    decoration: BoxDecoration(
                      color: Colors.white,
                      borderRadius: BorderRadius.circular(12),
                      border: Border.all(color: NyleColors.border),
                    ),
                    child: Column(
                      mainAxisAlignment: MainAxisAlignment.center,
                      children: [
                        Icon(action.icon, color: action.color),
                        const SizedBox(height: 8),
                        FittedBox(
                          child: Text(
                            action.label,
                            style: const TextStyle(fontWeight: FontWeight.w700),
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
              ),
            ),
          )
          .toList(),
    );
  }
}

class MiniAppGrid extends StatelessWidget {
  const MiniAppGrid({super.key, required this.apps});

  final List<MiniApp> apps;

  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(
      builder: (context, constraints) {
        final crossAxisCount = constraints.maxWidth > 560 ? 3 : 2;
        return GridView.builder(
          shrinkWrap: true,
          physics: const NeverScrollableScrollPhysics(),
          itemCount: apps.length,
          gridDelegate: SliverGridDelegateWithFixedCrossAxisCount(
            crossAxisCount: crossAxisCount,
            mainAxisSpacing: 10,
            crossAxisSpacing: 10,
            childAspectRatio: 1.2,
          ),
          itemBuilder: (context, index) {
            final app = apps[index];
            return MiniAppCard(app: app);
          },
        );
      },
    );
  }
}

class MiniAppCard extends StatelessWidget {
  const MiniAppCard({super.key, required this.app});

  final MiniApp app;

  @override
  Widget build(BuildContext context) {
    return InkWell(
      borderRadius: BorderRadius.circular(12),
      onTap: () => _openMiniApp(context, app.title),
      child: Container(
        padding: const EdgeInsets.all(14),
        decoration: BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.circular(12),
          border: Border.all(color: NyleColors.border),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Container(
              width: 38,
              height: 38,
              decoration: BoxDecoration(
                color: app.color.withValues(alpha: 0.10),
                borderRadius: BorderRadius.circular(10),
              ),
              child: Icon(app.icon, color: app.color, size: 21),
            ),
            const Spacer(),
            Text(
              app.title,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: const TextStyle(fontSize: 15, fontWeight: FontWeight.w800),
            ),
            const SizedBox(height: 4),
            Text(
              app.subtitle,
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: const TextStyle(
                color: NyleColors.slate,
                fontSize: 12,
                height: 1.25,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class RouteStatusCard extends StatelessWidget {
  const RouteStatusCard({super.key});

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: const [
              StatusPill(
                label: 'Processing',
                icon: Icons.sync,
                color: NyleColors.amber,
              ),
              Spacer(),
              Text(
                'RT-KE-2041',
                style: TextStyle(
                  color: NyleColors.muted,
                  fontWeight: FontWeight.w700,
                  fontSize: 12,
                ),
              ),
            ],
          ),
          const SizedBox(height: 14),
          const Text(
            'USDT to M-Pesa',
            style: TextStyle(fontSize: 18, fontWeight: FontWeight.w800),
          ),
          const SizedBox(height: 4),
          const Text(
            'KES 18,420 expected to arrive after payment confirmation.',
            style: TextStyle(color: NyleColors.slate, height: 1.45),
          ),
          const SizedBox(height: 16),
          const RouteTimeline(),
        ],
      ),
    );
  }
}

class RouteTimeline extends StatelessWidget {
  const RouteTimeline({super.key});

  @override
  Widget build(BuildContext context) {
    final steps = [
      ('Checked', true),
      ('Debited', true),
      ('Provider', true),
      ('Settled', false),
    ];
    return Row(
      children: [
        for (var i = 0; i < steps.length; i++) ...[
          Expanded(
            child: Column(
              children: [
                Container(
                  width: 22,
                  height: 22,
                  decoration: BoxDecoration(
                    color: steps[i].$2 ? NyleColors.blue : NyleColors.border,
                    shape: BoxShape.circle,
                  ),
                  child: steps[i].$2
                      ? const Icon(Icons.check, color: Colors.white, size: 14)
                      : null,
                ),
                const SizedBox(height: 6),
                FittedBox(
                  child: Text(
                    steps[i].$1,
                    style: TextStyle(
                      color: steps[i].$2 ? NyleColors.ink : NyleColors.muted,
                      fontSize: 11,
                      fontWeight: FontWeight.w700,
                    ),
                  ),
                ),
              ],
            ),
          ),
          if (i != steps.length - 1)
            Expanded(
              child: Container(
                height: 2,
                margin: const EdgeInsets.only(bottom: 24),
                color: steps[i].$2 ? NyleColors.blue : NyleColors.border,
              ),
            ),
        ],
      ],
    );
  }
}

class ActivityTile extends StatelessWidget {
  const ActivityTile({super.key, required this.activity});

  final Activity activity;

  @override
  Widget build(BuildContext context) {
    return Container(
      margin: const EdgeInsets.only(bottom: 10),
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: NyleColors.border),
      ),
      child: Row(
        children: [
          CircleAvatar(
            backgroundColor: activity.color.withValues(alpha: 0.10),
            child: Icon(activity.icon, color: activity.color, size: 20),
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  activity.title,
                  style: const TextStyle(fontWeight: FontWeight.w800),
                ),
                const SizedBox(height: 3),
                Text(
                  activity.subtitle,
                  style: const TextStyle(color: NyleColors.slate, fontSize: 12),
                ),
              ],
            ),
          ),
          const SizedBox(width: 8),
          Text(
            activity.amount,
            style: const TextStyle(fontWeight: FontWeight.w800),
          ),
        ],
      ),
    );
  }
}

class ProfileScreen extends StatelessWidget {
  const ProfileScreen({super.key, required this.profile, required this.onLock});

  final UserProfile profile;
  final VoidCallback onLock;

  @override
  Widget build(BuildContext context) {
    return ListView(
      padding: const EdgeInsets.fromLTRB(18, 8, 18, 24),
      children: [
        NyleCard(
          child: Row(
            children: [
              CircleAvatar(
                radius: 30,
                backgroundColor: NyleColors.blue,
                child: Text(
                  profile.initials,
                  style: const TextStyle(
                    color: Colors.white,
                    fontWeight: FontWeight.w900,
                    fontSize: 20,
                  ),
                ),
              ),
              const SizedBox(width: 14),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      profile.name,
                      style: const TextStyle(
                        fontSize: 18,
                        fontWeight: FontWeight.w800,
                      ),
                    ),
                    const SizedBox(height: 4),
                    Text(
                      profile.accountNumber,
                      style: const TextStyle(
                        color: NyleColors.slate,
                        fontWeight: FontWeight.w700,
                      ),
                    ),
                  ],
                ),
              ),
              IconButton(
                tooltip: 'Lock app',
                onPressed: onLock,
                icon: const Icon(Icons.lock_outline),
              ),
            ],
          ),
        ),
        const SizedBox(height: 14),
        NyleCard(
          child: Column(
            children: [
              ProfileRow(
                icon: Icons.verified_user_outlined,
                title: 'Verification',
                value: profile.kycLevel,
                color: NyleColors.teal,
              ),
              const Divider(height: 24),
              ProfileRow(
                icon: Icons.phone_iphone,
                title: 'Phone',
                value: profile.phone,
                color: NyleColors.blue,
              ),
              const Divider(height: 24),
              ProfileRow(
                icon: Icons.mail_outline,
                title: 'Email',
                value: profile.email,
                color: NyleColors.amber,
              ),
            ],
          ),
        ),
        const SizedBox(height: 14),
        NyleCard(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const Text(
                'Security',
                style: TextStyle(fontSize: 17, fontWeight: FontWeight.w800),
              ),
              const SizedBox(height: 12),
              ProfileRow(
                icon: Icons.pin_outlined,
                title: '4 digit PIN',
                value: 'Enabled',
                color: NyleColors.blue,
              ),
              const Divider(height: 24),
              ProfileRow(
                icon: Icons.fingerprint,
                title: 'Fingerprint login',
                value: profile.biometricsEnabled ? 'Enabled' : 'Off',
                color: NyleColors.teal,
              ),
              const Divider(height: 24),
              ProfileRow(
                icon: Icons.security_outlined,
                title: 'Transaction OTP',
                value: 'Required for large or unusual transfers',
                color: NyleColors.amber,
              ),
            ],
          ),
        ),
        const SizedBox(height: 14),
        NyleCard(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: const [
              Text(
                'Connected accounts',
                style: TextStyle(fontSize: 17, fontWeight: FontWeight.w800),
              ),
              SizedBox(height: 12),
              ProfileRow(
                icon: Icons.account_balance_wallet_outlined,
                title: 'M-Pesa',
                value: 'Ready',
                color: NyleColors.teal,
              ),
              Divider(height: 24),
              ProfileRow(
                icon: Icons.account_balance_outlined,
                title: 'Bank and PesaLink',
                value: 'Add account',
                color: NyleColors.blue,
              ),
              Divider(height: 24),
              ProfileRow(
                icon: Icons.currency_bitcoin,
                title: 'Crypto balances',
                value: 'Verify fully to unlock',
                color: NyleColors.amber,
              ),
            ],
          ),
        ),
      ],
    );
  }
}

class AppSidebar extends StatelessWidget {
  const AppSidebar({super.key, required this.profile, required this.onLock});

  final UserProfile profile;
  final VoidCallback onLock;

  @override
  Widget build(BuildContext context) {
    return Drawer(
      backgroundColor: Colors.white,
      child: SafeArea(
        child: Column(
          children: [
            Padding(
              padding: const EdgeInsets.all(18),
              child: Row(
                children: [
                  CircleAvatar(
                    backgroundColor: NyleColors.blue,
                    child: Text(
                      profile.initials,
                      style: const TextStyle(
                        color: Colors.white,
                        fontWeight: FontWeight.w800,
                      ),
                    ),
                  ),
                  const SizedBox(width: 12),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          profile.name,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: const TextStyle(fontWeight: FontWeight.w800),
                        ),
                        Text(
                          profile.accountNumber,
                          style: const TextStyle(
                            color: NyleColors.slate,
                            fontSize: 12,
                          ),
                        ),
                      ],
                    ),
                  ),
                ],
              ),
            ),
            const Divider(height: 1),
            Expanded(
              child: ListView(
                padding: const EdgeInsets.symmetric(vertical: 10),
                children: [
                  const Padding(
                    padding: EdgeInsets.fromLTRB(18, 10, 18, 8),
                    child: Text(
                      'ROUTING MINI APPS',
                      style: TextStyle(
                        color: NyleColors.muted,
                        fontSize: 11,
                        fontWeight: FontWeight.w900,
                        letterSpacing: 0.7,
                      ),
                    ),
                  ),
                  ...miniApps.map(
                    (app) => ListTile(
                      leading: CircleAvatar(
                        radius: 18,
                        backgroundColor: app.color.withValues(alpha: 0.10),
                        child: Icon(app.icon, color: app.color, size: 19),
                      ),
                      title: Text(
                        app.title,
                        style: const TextStyle(fontWeight: FontWeight.w700),
                      ),
                      subtitle: Text(app.subtitle),
                      onTap: () {
                        Navigator.of(context).pop();
                        _openMiniApp(context, app.title);
                      },
                    ),
                  ),
                  const Divider(),
                  ListTile(
                    leading: const Icon(Icons.help_outline),
                    title: const Text('Support'),
                    subtitle: const Text('Help, limits, and payment issues'),
                    onTap: () {
                      Navigator.of(context).pop();
                      _openMiniApp(context, 'Support');
                    },
                  ),
                ],
              ),
            ),
            Padding(
              padding: const EdgeInsets.all(14),
              child: OutlinedButton.icon(
                onPressed: () {
                  Navigator.of(context).pop();
                  onLock();
                },
                icon: const Icon(Icons.lock_outline),
                label: const Text('Lock app'),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class MiniAppScreen extends StatelessWidget {
  const MiniAppScreen({super.key, required this.title});

  final String title;

  @override
  Widget build(BuildContext context) {
    final app = miniApps.firstWhere(
      (item) => item.title == title,
      orElse: () => MiniApp(
        title: title,
        subtitle: 'NylePay workflow',
        icon: Icons.apps_outlined,
        color: NyleColors.blue,
      ),
    );

    return Scaffold(
      appBar: AppBar(title: Text(app.title)),
      body: ListView(
        padding: const EdgeInsets.all(18),
        children: [
          Container(
            padding: const EdgeInsets.all(18),
            decoration: BoxDecoration(
              color: app.color,
              borderRadius: BorderRadius.circular(14),
            ),
            child: Row(
              children: [
                Icon(app.icon, color: Colors.white, size: 34),
                const SizedBox(width: 14),
                Expanded(
                  child: Text(
                    app.subtitle,
                    style: const TextStyle(
                      color: Colors.white,
                      fontSize: 18,
                      fontWeight: FontWeight.w800,
                      height: 1.25,
                    ),
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(height: 16),
          NyleCard(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const Text(
                  'Transfer details',
                  style: TextStyle(fontSize: 18, fontWeight: FontWeight.w800),
                ),
                const SizedBox(height: 14),
                NyleTextField(
                  label: _sourceLabel(app.title),
                  icon: Icons.input,
                ),
                const SizedBox(height: 12),
                NyleTextField(
                  label: _destinationLabel(app.title),
                  icon: Icons.outbox_outlined,
                ),
                const SizedBox(height: 12),
                const NyleTextField(
                  label: 'Amount',
                  icon: Icons.payments_outlined,
                  keyboardType: TextInputType.number,
                ),
                const SizedBox(height: 16),
                SizedBox(
                  width: double.infinity,
                  child: FilledButton.icon(
                    onPressed: () {
                      ScaffoldMessenger.of(context).showSnackBar(
                        const SnackBar(
                          content: Text('Cost preview ready.'),
                          behavior: SnackBarBehavior.floating,
                        ),
                      );
                    },
                    icon: const Icon(Icons.payments_outlined),
                    label: const Text('Preview cost'),
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(height: 16),
          const NyleCard(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  'What happens next',
                  style: TextStyle(fontSize: 18, fontWeight: FontWeight.w800),
                ),
                SizedBox(height: 12),
                BehaviorLine(
                  title: 'Preview first',
                  body:
                      'NylePay shows fee, speed, steps, and final amount before money moves.',
                ),
                BehaviorLine(
                  title: 'Confirm with PIN',
                  body:
                      'The app asks for PIN or fingerprint before sending money.',
                ),
                BehaviorLine(
                  title: 'Track every transfer',
                  body: 'Each transfer gets a timeline from start to arrival.',
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }

  String _sourceLabel(String title) {
    if (title.contains('Top')) return 'Top up from';
    if (title.contains('Pay')) return 'Pay from';
    if (title.contains('Crypto')) return 'Crypto source';
    if (title.contains('Withdraw')) return 'Withdraw from';
    return 'From';
  }

  String _destinationLabel(String title) {
    if (title.contains('Top')) return 'NylePay wallet';
    if (title.contains('Pay')) return 'Till, Paybill, or Pochi details';
    if (title.contains('Crypto')) {
      return 'M-Pesa, Airtel Money, bank, or wallet';
    }
    if (title.contains('Withdraw')) return 'Destination account';
    return 'To';
  }
}

class BehaviorLine extends StatelessWidget {
  const BehaviorLine({super.key, required this.title, required this.body});

  final String title;
  final String body;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 14),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Icon(Icons.check_circle, color: NyleColors.teal, size: 20),
          const SizedBox(width: 10),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  title,
                  style: const TextStyle(fontWeight: FontWeight.w800),
                ),
                const SizedBox(height: 3),
                Text(body, style: const TextStyle(color: NyleColors.slate)),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class ProfileRow extends StatelessWidget {
  const ProfileRow({
    super.key,
    required this.icon,
    required this.title,
    required this.value,
    required this.color,
  });

  final IconData icon;
  final String title;
  final String value;
  final Color color;

  @override
  Widget build(BuildContext context) {
    return Row(
      children: [
        CircleAvatar(
          radius: 18,
          backgroundColor: color.withValues(alpha: 0.10),
          child: Icon(icon, color: color, size: 19),
        ),
        const SizedBox(width: 12),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(title, style: const TextStyle(fontWeight: FontWeight.w800)),
              const SizedBox(height: 2),
              Text(value, style: const TextStyle(color: NyleColors.slate)),
            ],
          ),
        ),
      ],
    );
  }
}

class VerifyCard extends StatelessWidget {
  const VerifyCard({
    super.key,
    required this.title,
    required this.subtitle,
    required this.controller,
    required this.verified,
    required this.icon,
    this.onVerify,
  });

  final String title;
  final String subtitle;
  final TextEditingController controller;
  final bool verified;
  final IconData icon;
  final VoidCallback? onVerify;

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(icon, color: NyleColors.blue),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      title,
                      style: const TextStyle(fontWeight: FontWeight.w800),
                    ),
                    Text(
                      subtitle,
                      style: const TextStyle(
                        color: NyleColors.slate,
                        fontSize: 12,
                      ),
                    ),
                  ],
                ),
              ),
              if (verified)
                const StatusPill(
                  label: 'Done',
                  icon: Icons.check,
                  color: NyleColors.teal,
                ),
            ],
          ),
          if (!verified) ...[
            const SizedBox(height: 14),
            NyleTextField(
              controller: controller,
              label: '6 digit code',
              icon: Icons.numbers,
              maxLength: 6,
              keyboardType: TextInputType.number,
            ),
            if (onVerify != null) ...[
              const SizedBox(height: 10),
              SizedBox(
                width: double.infinity,
                child: OutlinedButton(
                  onPressed: onVerify,
                  child: const Text('Verify'),
                ),
              ),
            ],
          ],
        ],
      ),
    );
  }
}

class NyleTextField extends StatelessWidget {
  const NyleTextField({
    super.key,
    this.controller,
    required this.label,
    required this.icon,
    this.keyboardType,
    this.obscureText = false,
    this.maxLength,
  });

  final TextEditingController? controller;
  final String label;
  final IconData icon;
  final TextInputType? keyboardType;
  final bool obscureText;
  final int? maxLength;

  @override
  Widget build(BuildContext context) {
    return TextField(
      controller: controller,
      keyboardType: keyboardType,
      obscureText: obscureText,
      maxLength: maxLength,
      decoration: InputDecoration(
        counterText: '',
        hintText: label,
        prefixIcon: Icon(icon),
        filled: true,
        fillColor: NyleColors.field,
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: const BorderSide(color: NyleColors.border),
        ),
        enabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: const BorderSide(color: NyleColors.border),
        ),
        focusedBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: const BorderSide(color: NyleColors.blue, width: 1.5),
        ),
      ),
    );
  }
}

class NyleCard extends StatelessWidget {
  const NyleCard({super.key, required this.child});

  final Widget child;

  @override
  Widget build(BuildContext context) {
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(16),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: NyleColors.border),
        boxShadow: const [
          BoxShadow(
            color: Color(0x0A0F172A),
            blurRadius: 16,
            offset: Offset(0, 8),
          ),
        ],
      ),
      child: child,
    );
  }
}

class BrandLockup extends StatelessWidget {
  const BrandLockup({super.key, this.compact = false, this.centered = false});

  final bool compact;
  final bool centered;

  @override
  Widget build(BuildContext context) {
    final content = Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Container(
          width: compact ? 34 : 44,
          height: compact ? 34 : 44,
          decoration: BoxDecoration(
            color: NyleColors.blue,
            borderRadius: BorderRadius.circular(10),
          ),
          child: Icon(
            Icons.route_outlined,
            color: Colors.white,
            size: compact ? 19 : 24,
          ),
        ),
        const SizedBox(width: 10),
        Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(
              'NylePay',
              style: TextStyle(
                fontSize: compact ? 17 : 22,
                fontWeight: FontWeight.w900,
                color: NyleColors.ink,
                height: 1,
              ),
            ),
            if (!compact)
              const Text(
                'One account. Many ways to move money.',
                style: TextStyle(
                  color: NyleColors.slate,
                  fontSize: 12,
                  fontWeight: FontWeight.w700,
                ),
              ),
          ],
        ),
      ],
    );

    if (centered) {
      return Center(child: content);
    }
    return content;
  }
}

class StepDots extends StatelessWidget {
  const StepDots({super.key, required this.current, required this.total});

  final int current;
  final int total;

  @override
  Widget build(BuildContext context) {
    return Row(
      children: List.generate(
        total,
        (index) => Expanded(
          child: AnimatedContainer(
            duration: const Duration(milliseconds: 180),
            height: 5,
            margin: EdgeInsets.only(right: index == total - 1 ? 0 : 8),
            decoration: BoxDecoration(
              color: index <= current ? NyleColors.blue : NyleColors.border,
              borderRadius: BorderRadius.circular(99),
            ),
          ),
        ),
      ),
    );
  }
}

class PinDots extends StatelessWidget {
  const PinDots({super.key, required this.length});

  final int length;

  @override
  Widget build(BuildContext context) {
    return Row(
      mainAxisAlignment: MainAxisAlignment.center,
      children: List.generate(
        4,
        (index) => AnimatedContainer(
          duration: const Duration(milliseconds: 160),
          width: 16,
          height: 16,
          margin: const EdgeInsets.symmetric(horizontal: 7),
          decoration: BoxDecoration(
            color: index < length ? NyleColors.blue : Colors.transparent,
            border: Border.all(
              color: index < length ? NyleColors.blue : NyleColors.border,
              width: 1.5,
            ),
            shape: BoxShape.circle,
          ),
        ),
      ),
    );
  }
}

class NumberPad extends StatelessWidget {
  const NumberPad({
    super.key,
    required this.onTap,
    required this.onDelete,
    this.onBiometric,
  });

  final ValueChanged<String> onTap;
  final VoidCallback onDelete;
  final VoidCallback? onBiometric;

  @override
  Widget build(BuildContext context) {
    final keys = ['1', '2', '3', '4', '5', '6', '7', '8', '9'];
    return SizedBox(
      width: 300,
      child: Column(
        children: [
          for (var row = 0; row < 3; row++)
            Row(
              children: [
                for (var col = 0; col < 3; col++)
                  Expanded(
                    child: PadButton(
                      label: keys[row * 3 + col],
                      onTap: () => onTap(keys[row * 3 + col]),
                    ),
                  ),
              ],
            ),
          Row(
            children: [
              Expanded(
                child: PadButton(icon: Icons.fingerprint, onTap: onBiometric),
              ),
              Expanded(
                child: PadButton(label: '0', onTap: () => onTap('0')),
              ),
              Expanded(
                child: PadButton(
                  icon: Icons.backspace_outlined,
                  onTap: onDelete,
                ),
              ),
            ],
          ),
        ],
      ),
    );
  }
}

class PadButton extends StatelessWidget {
  const PadButton({super.key, this.label, this.icon, this.onTap});

  final String? label;
  final IconData? icon;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.all(6),
      child: InkWell(
        borderRadius: BorderRadius.circular(44),
        onTap: onTap,
        child: Container(
          height: 64,
          decoration: BoxDecoration(
            color: onTap == null ? Colors.transparent : Colors.white,
            shape: BoxShape.circle,
            border: Border.all(
              color: onTap == null ? Colors.transparent : NyleColors.border,
            ),
          ),
          child: Center(
            child: icon != null
                ? Icon(
                    icon,
                    color: onTap == null ? NyleColors.border : NyleColors.ink,
                  )
                : Text(
                    label ?? '',
                    style: const TextStyle(
                      fontSize: 22,
                      fontWeight: FontWeight.w800,
                    ),
                  ),
          ),
        ),
      ),
    );
  }
}

class StatusPill extends StatelessWidget {
  const StatusPill({
    super.key,
    required this.label,
    required this.icon,
    required this.color,
    this.foreground,
  });

  final String label;
  final IconData icon;
  final Color color;
  final Color? foreground;

  @override
  Widget build(BuildContext context) {
    final textColor = foreground ?? color;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 5),
      decoration: BoxDecoration(
        color: color.withValues(alpha: foreground == null ? 0.11 : 0.24),
        borderRadius: BorderRadius.circular(99),
        border: Border.all(color: color.withValues(alpha: 0.18)),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Icon(icon, color: textColor, size: 13),
          const SizedBox(width: 4),
          Text(
            label,
            style: TextStyle(
              color: textColor,
              fontSize: 11,
              fontWeight: FontWeight.w800,
            ),
          ),
        ],
      ),
    );
  }
}

class SectionTitle extends StatelessWidget {
  const SectionTitle({super.key, required this.title, required this.action});

  final String title;
  final String action;

  @override
  Widget build(BuildContext context) {
    return Row(
      children: [
        Text(
          title,
          style: const TextStyle(fontSize: 18, fontWeight: FontWeight.w900),
        ),
        const Spacer(),
        Text(
          action,
          style: const TextStyle(
            color: NyleColors.blue,
            fontWeight: FontWeight.w800,
            fontSize: 12,
          ),
        ),
      ],
    );
  }
}

void _openMiniApp(BuildContext context, String title) {
  Navigator.of(
    context,
  ).push(MaterialPageRoute<void>(builder: (_) => MiniAppScreen(title: title)));
}

class NyleApiClient {
  static const String baseUrl = 'https://nyle-pay.onrender.com';

  Future<void> requestEmailCode({
    required String fullName,
    required String email,
    required String password,
    required bool signup,
  }) async {
    final response = await http.post(
      Uri.parse('$baseUrl/api/auth/business-access/request'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode({
        'fullName': fullName,
        'email': email,
        'password': password,
        'mode': signup ? 'signup' : 'signin',
      }),
    );
    _check(response);
  }

  Future<ApiSession> confirmEmailCode({
    required String email,
    required String code,
  }) async {
    final response = await http.post(
      Uri.parse('$baseUrl/api/auth/business-access/confirm'),
      headers: {'Content-Type': 'application/json'},
      body: jsonEncode({'email': email, 'code': code}),
    );
    final json = _check(response);
    return ApiSession.fromJson(json['data'] as Map<String, dynamic>? ?? {});
  }

  Map<String, dynamic> _check(http.Response response) {
    final body = response.body.isEmpty
        ? <String, dynamic>{}
        : jsonDecode(response.body) as Map<String, dynamic>;
    final ok =
        response.statusCode >= 200 &&
        response.statusCode < 300 &&
        body['success'] == true;
    if (!ok) {
      throw NyleApiException(
        (body['message'] as String?) ?? 'Request failed. Please try again.',
      );
    }
    return body;
  }
}

class ApiSession {
  const ApiSession({
    required this.token,
    required this.userId,
    required this.email,
    required this.fullName,
    required this.accountNumber,
    required this.emailVerified,
  });

  factory ApiSession.fromJson(Map<String, dynamic> json) {
    return ApiSession(
      token: (json['token'] ?? '').toString(),
      userId: json['userId'] is int ? json['userId'] as int : null,
      email: (json['email'] ?? '').toString(),
      fullName: (json['fullName'] ?? '').toString(),
      accountNumber: (json['accountNumber'] ?? '').toString(),
      emailVerified: json['emailVerified'] == true,
    );
  }

  final String token;
  final int? userId;
  final String email;
  final String fullName;
  final String accountNumber;
  final bool emailVerified;
}

class NyleApiException implements Exception {
  const NyleApiException(this.message);

  final String message;
}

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

  final String name;
  final String email;
  final String phone;
  final String accountNumber;
  final String kycLevel;
  final bool biometricsEnabled;
  final String token;
  final int? userId;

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

const miniApps = [
  MiniApp(
    title: 'Move Money',
    subtitle: 'Wallet, M-Pesa, Airtel, bank, and PesaLink transfers',
    icon: Icons.route_outlined,
    color: NyleColors.blue,
  ),
  MiniApp(
    title: 'Top Up',
    subtitle: 'Fund wallet from M-Pesa, card, bank, or PayPal',
    icon: Icons.add_card_outlined,
    color: NyleColors.teal,
  ),
  MiniApp(
    title: 'Pay Local',
    subtitle: 'Till, Paybill, Pochi, and send money',
    icon: Icons.storefront_outlined,
    color: NyleColors.amber,
  ),
  MiniApp(
    title: 'Withdraw',
    subtitle: 'Send wallet value to M-Pesa, Airtel, bank, or PesaLink',
    icon: Icons.account_balance_outlined,
    color: Color(0xFF7C3AED),
  ),
  MiniApp(
    title: 'Cash Out Crypto',
    subtitle: 'Turn supported crypto into useful local money',
    icon: Icons.currency_bitcoin,
    color: Color(0xFF0891B2),
  ),
  MiniApp(
    title: 'Activity',
    subtitle: 'Transfers, receipts, and reversals',
    icon: Icons.receipt_long_outlined,
    color: Color(0xFF475569),
  ),
  MiniApp(
    title: 'Recipients',
    subtitle: 'Saved numbers, accounts, tills, and paybills',
    icon: Icons.contacts_outlined,
    color: Color(0xFF16A34A),
  ),
];

const sampleActivities = [
  Activity(
    title: 'M-Pesa top up',
    subtitle: 'Completed today at 09:42',
    amount: '+KES 8,500',
    icon: Icons.add_card_outlined,
    color: NyleColors.teal,
  ),
  Activity(
    title: 'Paybill payment',
    subtitle: 'Kenya Power account 371982',
    amount: '-KES 1,250',
    icon: Icons.storefront_outlined,
    color: NyleColors.amber,
  ),
  Activity(
    title: 'Wallet to bank',
    subtitle: 'PesaLink transfer completed',
    amount: '-KES 12,000',
    icon: Icons.account_balance_outlined,
    color: NyleColors.blue,
  ),
];

abstract final class NyleColors {
  static const blue = Color(0xFF2563EB);
  static const blueSoft = Color(0xFFEFF6FF);
  static const blueBorder = Color(0xFFBFDBFE);
  static const teal = Color(0xFF0D9488);
  static const amber = Color(0xFFD97706);
  static const ink = Color(0xFF0F172A);
  static const slate = Color(0xFF475569);
  static const muted = Color(0xFF94A3B8);
  static const border = Color(0xFFE2E8F0);
  static const canvas = Color(0xFFF8FAFC);
  static const field = Color(0xFFF8FAFC);
}
