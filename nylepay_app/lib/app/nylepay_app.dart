part of '../main.dart';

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
  final _sessionStore = SessionStore();
  final _api = NyleApiClient();
  AppStage _stage = AppStage.onboarding;
  int _tab = 0;
  LocalPinVerifier? _pinVerifier;
  bool _biometricsEnabled = true;
  UserProfile _profile = UserProfile.sample();
  bool _loadingSession = true;

  @override
  void initState() {
    super.initState();
    _restoreSession();
  }

  Future<void> _restoreSession() async {
    final session = await _sessionStore.load();
    if (!mounted) return;
    setState(() {
      if (session != null) {
        _profile = session.profile;
        _pinVerifier = session.pinVerifier;
        _biometricsEnabled = session.biometricsEnabled;
        _stage = AppStage.passcode;
      } else {
        _stage = AppStage.onboarding;
      }
      _loadingSession = false;
    });
  }

  void _completeOnboarding(
    UserProfile profile,
    LocalPinVerifier pinVerifier,
    String? rawPin,
    bool biometrics,
  ) {
    setState(() {
      _profile = profile;
      _pinVerifier = pinVerifier;
      _biometricsEnabled = biometrics;
      _stage = AppStage.app;
    });
    _sessionStore.save(
      profile: profile,
      pinVerifier: pinVerifier,
      biometricsEnabled: biometrics,
    );
    if (rawPin != null) {
      _api.saveAppPin(token: profile.token, pin: rawPin).catchError((_) {});
    }
  }

  void _lock() {
    setState(() => _stage = AppStage.passcode);
  }

  void _unlock() {
    setState(() => _stage = AppStage.app);
    _sessionStore.touch();
  }

  @override
  Widget build(BuildContext context) {
    if (_loadingSession) {
      return const Scaffold(body: Center(child: CircularProgressIndicator()));
    }

    return switch (_stage) {
      AppStage.onboarding => OnboardingFlow(onComplete: _completeOnboarding),
      AppStage.passcode =>
        _pinVerifier == null
            ? OnboardingFlow(onComplete: _completeOnboarding)
            : PasscodeScreen(
                pinVerifier: _pinVerifier!,
                biometricsEnabled: _biometricsEnabled,
                onUnlock: _unlock,
              ),
      AppStage.app =>
        _pinVerifier == null
            ? OnboardingFlow(onComplete: _completeOnboarding)
            : MainScaffold(
                profile: _profile,
                pinVerifier: _pinVerifier!,
                biometricsEnabled: _biometricsEnabled,
                currentTab: _tab,
                onTabChanged: (index) => setState(() => _tab = index),
                onLock: _lock,
              ),
    };
  }
}

enum AppStage { onboarding, passcode, app }

class MainScaffold extends StatelessWidget {
  const MainScaffold({
    super.key,
    required this.profile,
    required this.pinVerifier,
    required this.biometricsEnabled,
    required this.currentTab,
    required this.onTabChanged,
    required this.onLock,
  });

  final UserProfile profile;
  final LocalPinVerifier pinVerifier;
  final bool biometricsEnabled;
  final int currentTab;
  final ValueChanged<int> onTabChanged;
  final VoidCallback onLock;

  @override
  Widget build(BuildContext context) {
    final page = currentTab == 0
        ? HomeScreen(
            profile: profile,
            pinVerifier: pinVerifier,
            biometricsEnabled: biometricsEnabled,
          )
        : ProfileScreen(profile: profile, onLock: onLock);

    return Scaffold(
      drawer: AppSidebar(
        profile: profile,
        pinVerifier: pinVerifier,
        biometricsEnabled: biometricsEnabled,
        onLock: onLock,
      ),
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
